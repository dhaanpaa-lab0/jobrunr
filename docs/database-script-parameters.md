# Using parameters in database scripts

A tool with an `sql:` script runs against a stored database connection
(PostgreSQL, MariaDB, MongoDB or DuckDB). The script text is a Go
[`text/template`](https://pkg.go.dev/text/template). The parameters the user
fills in on the run form are substituted into it **before** the script runs.

This is plain text substitution, not bind parameters. Nothing is sent to the
database separately from the statement. Safety comes entirely from the quoting
functions below, so use them.

## The basics

```yaml
title: Orders for a customer
connection: "{{.db}}"
sql: |-
    SELECT id, total FROM orders WHERE customer = {{.customer | sqlq}};
tool_parameters:
  - param_name: db
    param_label: Connection
    param_type: connection
    param_driver: postgres
    param_options: {}
  - param_name: customer
    param_label: Customer
    param_options: {}
```

- `{{.name}}` is the value of the parameter `param_name: name`.
- `{{.global.KEY}}` is a global setting; `{{.env.NAME}}` is a server
  environment variable. `global` and `env` are reserved parameter names.
- `connection:` is itself a template. `param_type: connection` renders a
  dropdown of stored connections, and `param_driver` limits it to one driver.
- `param_env: SOME_VAR` fills a parameter from the server environment when the
  user leaves it empty.
- A parameter that has no value is an error (`missingkey=error`), so the job
  fails before anything runs rather than running a half-built script.
- Every value arrives as a **string**, whatever the user typed.

## Quoting functions

| Function | Use for | PostgreSQL / DuckDB | MariaDB | MongoDB |
|----------|---------|---------------------|---------|---------|
| `{{.v \| sqlq}}` | a value | `'O''Brien'` (`E'...'` if it has a backslash) | `'O''Brien'`, backslash doubled | `"O'Brien"` (JSON string) |
| `{{.v \| sqlid}}` | a table/column name | `"my ""t"""` | `` `my``t` `` | JSON string (same as `sqlq`) |
| `{{.v}}` | nothing user-supplied | pasted as-is | pasted as-is | pasted as-is |

The functions pick their dialect from the connection the job runs against, so
the same tool text is correct for each driver. `jsonq` is also available
everywhere and always quotes as a JSON string.

Both functions reject values containing a NUL character, and `sqlid` rejects an
empty name.

**A bare `{{.v}}` is not escaped.** A user who types `1; DROP TABLE orders`
gets exactly that in the script. Use it only for values that cannot be
user-controlled (a `param_options` dropdown you wrote, or a `global` setting).
The dropdown restricts what the form offers, but I found no server-side check
that a submitted value is one of the options, so treat API callers as free to
send anything.

## PostgreSQL

- `sqlq` for values, `sqlid` for table and column names.
- A string literal is an untyped constant in PostgreSQL, so `WHERE id = '42'`
  works against an integer column. Cast when the context needs a type:
  `{{.n | sqlq}}::int`, `{{.d | sqlq}}::date`.
- A script may hold several statements. Each result set prints as a table.

```sql
SELECT * FROM {{.table | sqlid}}
WHERE created_at >= {{.since | sqlq}}::timestamptz
ORDER BY 1
LIMIT {{.limit | sqlq}}::int;
```

## MariaDB

- Quoting differs from PostgreSQL: backslash is an escape character in MariaDB
  string literals, so `sqlq` doubles it. Identifiers use backticks.
- **`LIMIT` and `OFFSET` need a number, not a string.** `LIMIT '10'` is a syntax
  error. Either hard-code the limit, or use a `param_options` dropdown with
  fixed numbers and a bare `{{.limit}}`.
- MariaDB converts strings to numbers and dates when comparing, so
  `WHERE id = '42'` works. It also means `WHERE name = '0'` can match more than
  you expect on a numeric-looking column; compare like with like.
- Parameters inside `SELECT ... INTO`, `LOAD DATA` paths and similar file
  statements are still just quoted text. Don't let users choose file paths.

## DuckDB

- DuckDB uses the PostgreSQL quoting (`E'...'` strings, `"..."` identifiers).
- Statements run one after another on a single connection, split on
  semicolons. Semicolons inside quoted strings, quoted identifiers and comments
  do not split, so a value containing `;` is safe when quoted with `sqlq`.
  Temporary tables and `SET` carry over between statements.
- Use `sqlq` for file paths too:
  `SELECT * FROM read_csv({{.path | sqlq}})`. A path is a value, but it lets
  the user read any file the server process can read, so restrict who can run
  the tool (see `submit_password_hash`) or use a fixed dropdown of paths.
- Cast when types matter: `CAST({{.n | sqlq}} AS INTEGER)`.
- The `database` of the connection is a file path, or `:memory:` for a fresh
  database on every run.

## MongoDB

A MongoDB script is a JSON object holding a collection and an aggregation
pipeline, not a query language:

```json
{
  "database": "shop",
  "collection": "orders",
  "pipeline": [ { "$match": { "customer": "ACME" } } ]
}
```

- `database` is optional and defaults to the connection's database.
- `collection` and a non-empty `pipeline` are required.
- A bare `[ ... ]` pipeline is rejected, because it has no collection.
- The script is parsed as MongoDB **extended JSON**, so `{"$oid": "..."}`,
  `{"$date": "..."}` and `{"$numberLong": "..."}` work.
- Results print as a table whose columns are the top-level fields. Nested
  values print as JSON.

### Passing parameters into a pipeline

Parameters are substituted into the JSON text, so a parameter has to produce a
valid JSON value *in the position where you put it*. Use `sqlq` (or `jsonq`)
and **do not add your own quotes around it**. It already emits the surrounding
double quotes.

```yaml
title: MongoDB - Orders for a customer
connection: "{{.db}}"
sql: |-
    {
      "collection": "orders",
      "pipeline": [
        {"$match": {"customer": {{.customer | sqlq}}}},
        {"$group": {"_id": "$customer", "orders": {"$sum": 1}, "total": {"$sum": "$total"}}}
      ]
    }
tool_parameters:
  - param_name: db
    param_label: Connection
    param_type: connection
    param_driver: mongodb
    param_options: {}
  - param_name: customer
    param_label: Customer
    param_options: {}
```

Correct: `"customer": {{.customer | sqlq}}` renders `"customer": "ACME"`.
Wrong: `"customer": "{{.customer | sqlq}}"` renders `""ACME""`, which is invalid
JSON.

Because every parameter is a string, typed values need extended JSON wrappers,
with the quoted string inside:

| Wanted type | Write | Renders |
|-------------|-------|---------|
| string | `{{.v \| sqlq}}` | `"ACME"` |
| ObjectId | `{"$oid": {{.id \| sqlq}}}` | `{"$oid": "65f0..."}` |
| date | `{"$date": {{.since \| sqlq}}}` | `{"$date": "2026-01-01T00:00:00Z"}` |
| 32-bit int | `{"$numberInt": {{.n \| sqlq}}}` | `{"$numberInt": "5"}` |
| 64-bit int | `{"$numberLong": {{.n \| sqlq}}}` | `{"$numberLong": "5"}` |
| double | `{"$numberDouble": {{.n \| sqlq}}}` | `{"$numberDouble": "1.5"}` |
| decimal | `{"$numberDecimal": {{.n \| sqlq}}}` | `{"$numberDecimal": "9.99"}` |

An example with a date range, a numeric threshold and a limit:

```json
{
  "collection": "orders",
  "pipeline": [
    {"$match": {
      "placed": {"$gte": {"$date": {{.from | sqlq}}}, "$lt": {"$date": {{.to | sqlq}}}},
      "total":  {"$gte": {"$numberDouble": {{.min | sqlq}}}}
    }},
    {"$sort": {"total": -1}},
    {"$limit": 100}
  ]
}
```

A bad value fails cleanly with an `invalid MongoDB script JSON` error before
anything is sent to the server (for example, `{"$numberInt": "abc"}`).

Field names can be parameters too. In MongoDB `sqlid` is the same as `sqlq`,
and a JSON key is a string, so this works:

```json
{"$match": { {{.field | sqlid}}: {{.value | sqlq}} }}
```

### Things to watch out for in MongoDB scripts

- **Never paste a bare `{{.v}}`.** A user can close the string or the object
  and add any operator, for example `"x"}}, {"$out": "orders"}, {"$match": {"a":
  "`. `sqlq` escapes quotes and backslashes, which prevents this for values and
  keys.
- **Operators are not parameterizable safely.** Don't build `$gt` or a stage
  name from user input. Offer a fixed dropdown and write each pipeline
  variation yourself (or put the choice in `param_options` and use a bare
  `{{.op}}`, understanding the caveat above on server-side checks).
- **The pipeline can write.** `$out` and `$merge` stages modify the database,
  and the connection's user decides what is allowed. Give tool connections a
  read-only MongoDB user unless the tool is meant to write.
- **`$where` and `$function` run JavaScript** on the server. Don't put a
  parameter inside one, since `sqlq` makes a valid JSON string, not a safe
  JavaScript string.
- **Everything is a string until you wrap it.** `{"qty": {{.n | sqlq}}}`
  matches documents whose `qty` is the string `"5"`, not the number 5. This
  returns zero rows with no error. Use `$numberInt`/`$numberLong`/`$numberDouble`.
- **`$oid` must be exactly 24 hex characters.** Anything else is an invalid
  script error.
- **Dates are UTC.** Use RFC 3339 (`2026-01-01T00:00:00Z`); table output also
  prints dates in UTC.
- **Results are capped at 1000 rows in the table** (the full set goes to CSV
  when `csv: true`). Put `$limit` in the pipeline for large collections, since
  the whole pipeline still runs on the server.
- **Strict JSON.** No comments, no trailing commas, no single-quoted strings,
  no `ObjectId("...")` / `ISODate("...")` shell syntax.
- **Authentication source.** If the user is defined in a database other than
  `admin`, set *Auth source* on the connection.

## General things to watch out for

- **Quote at the point of use**, not on the form. Users should type plain text
  (`O'Brien`); the template adds the quoting.
- **Don't double-quote**: `'{{.v | sqlq}}'` gives `''O''Brien''` in SQL. The
  function already adds the quotes.
- **A quoted value is still a string**. Cast it (`::int`, `CAST(... AS ...)`)
  or use extended JSON wrappers in MongoDB when the type matters.
- **Quoted identifiers are case-sensitive** in PostgreSQL and DuckDB. `sqlid`
  of `Orders` finds only a table created as `"Orders"`, not `orders`.
- **You can't parameterize everything.** Keywords, operators, sort direction,
  `LIMIT` on MariaDB and so on can't be quoted. Use a dropdown with fixed
  options and write the options yourself.
- **Empty values**: a field left blank is an empty string (`''`), not `NULL`.
  Use `NULLIF({{.v | sqlq}}, '')` if blank should mean NULL.
- **Restrict who can run powerful tools**: use `disable_immediate` and
  `submit_password_hash` for tools that can change data.
- JavaScript tools are different: their parameters are in the `args` object, not
  templates. See the README.
