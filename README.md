# Job Runner

Job Runner is a small web application that runs predefined command-line tools
(iperf3, ping, traceroute, ...) on the host and streams their output live to
your browser. Tools are described in simple YAML files, so adding a new one
requires no code changes.

- **Backend:** Go + [Fiber](https://gofiber.io), BoltDB job queue, Server-Sent Events for live output
- **Frontend:** server-rendered HTML with [templ](https://templ.guide), [htmx](https://htmx.org) and a little [Alpine.js](https://alpinejs.dev); Bootstrap (Flatly) CSS. No Node.js or JavaScript build step: all assets are embedded in the Go binary
- **Task runner:** [Task](https://taskfile.dev)
- **Default port:** `8089`

## Requirements

| Purpose | Needs |
|---|---|
| Build / develop | Go 1.26.3+, [Task](https://taskfile.dev/installation/) (the `templ` tool is pinned in `go.mod` and run as `go tool templ`) |
| Live reload (optional) | [air](https://github.com/air-verse/air) |
| Run the bundled tools | `iperf3`, `ping`, `traceroute` on the host's `PATH` |
| `mongosh` tools (optional) | The [MongoDB Shell](https://www.mongodb.com/docs/mongodb-shell/) (`mongosh`) on `PATH` or at `JOBRUNR_MONGOSH_BIN` |
| Containers (optional) | Docker with buildx |

## Quick start

```sh
task dev
```

This generates the templ templates, then runs `templ generate --watch` next to the
backend (with `air` for live reload if installed, otherwise `go run .`), on
whatever OS you are on. Open http://localhost:8089; edits to `.go` and `.templ`
files rebuild automatically (reload the browser page to see them).

The `*_templ.go` files are generated and git-ignored. On a fresh clone run
`task generate` (the build tasks and the Dockerfile do this for you) before a
plain `go build`.

## Command line

The CLI is built with [cobra](https://cobra.dev).

| Command | Description |
|---|---|
| `jobrunr` / `jobrunr serve` | Start the web UI and API server (running with no command is the same as `serve`) |
| `jobrunr config` | Print the effective configuration (handy to check what wins) |
| `jobrunr --help` | Usage and flags |

Global flags: `--config <file>`, `--brand`, `--port`, `--workers`, `--retention-days`, `--disable-external-editor`, `--mongosh-bin`.

```sh
./jobrunr --port 9000 --workers 8
./jobrunr config --config /etc/jobrunr.yaml
```

## Configuration

Settings are resolved by [viper](https://github.com/spf13/viper). From highest to
lowest precedence:

1. command-line flags
2. real environment variables (`JOBRUNR_*`)
3. a `.env` file in the directory you start it from (copy `.env.example`)
4. a config file: `jobrunr.yaml` / `.json` / `.toml` in the working directory, or
   the file given with `--config` (copy `jobrunr.example.yaml`)
5. built-in defaults

`.env` and `jobrunr.*` config files are git-ignored (and excluded from the Docker
build context) because they can hold secrets; the `.example` files are committed.
A missing default config file is fine; an explicit `--config` that doesn't exist is an error.

| Setting | Flag | Environment variable | Config file key | Default | Description |
|---|---|---|---|---|---|
| Brand | `--brand` | `JOBRUNR_BRAND` | `brand` | `Job Runner` | Product name shown in the navbar, browser tab title and server name (max 60 characters) |
| Port | `--port` | `JOBRUNR_PORT` | `port` | `8089` | Port to listen on |
| Workers | `--workers` | `JOBRUNR_WORKERS` | `workers` | `4` | Queued jobs that may run at the same time |
| Retention | `--retention-days` | `JOBRUNR_RETENTION_DAYS` | `retention_days` | `30` | Days to keep finished jobs; `0` keeps everything |
| mongosh binary | `--mongosh-bin` | `JOBRUNR_MONGOSH_BIN` | `mongosh_bin` | `mongosh` on `PATH` | MongoDB Shell executable used by [mongosh tools](#mongosh-tools) |
| Disable external editors | `--disable-external-editor` | `JOBRUNR_DISABLE_EXTERNAL_EDITOR` | `disable_external_editor` | `false` | Never launch local editors for scripts, even on localhost (see [External editors](#external-editors-localhost-only)) |

Invalid values log a warning and fall back to the default.

In Docker, pass them with `-e JOBRUNR_BRAND="Acme Ops"`, `--env-file .env`, or mount a
config file (see [README.docker.md](README.docker.md)).

## Tasks

Run `task --list` for the full list.

| Task | Description |
|---|---|
| `task dev` | Run in dev mode on the current OS (templ watch + live-reloading backend) |
| `task generate` | Generate Go code from the `.templ` templates |
| `task test` | Generate templates and run all Go tests |
| `task build-all` | Build binaries for linux/amd64, linux/arm64 and darwin/arm64 into `deploy/` |
| `task build-amd64-linux`, `build-arm-linux`, `build-arm-macos` | Build a single target |
| `task package` | Build everything and lay out `deploy/<os>/<arch>/` with the binary and `tools/` |
| `task clean` | Remove `deploy/` |
| `task docker-build` | Build the Docker image |
| `task docker-build-multi` | Build a multi-arch image (amd64 + arm64) locally |
| `task docker-build-push TAG=registry/user/jobrunr:latest` | Build and push a multi-arch image |

See [README.docker.md](README.docker.md) for Docker details.

## Running a build

The binary serves the UI (assets embedded) and the API and expects a `tools/` directory next
to it:

```sh
task package
cd deploy/linux/amd64   # or darwin/arm64, linux/arm64
./jobrunr
```

Then open http://localhost:8089.

## Defining tools

Each `*.tool.yaml` file in `tools/` defines one tool (other files are ignored). For example `tools/run_ping.tool.yaml`:

```yaml
title: "Ping another IP"
command: "ping -c {{.pingCount}} {{.serverIP}}"
tool_parameters:
  - param_name: "serverIP"
    param_label: "Server Name"
    param_options: {}
  - param_name: "pingCount"
    param_label: "Ping Count"
    param_options: {}
```

- `title`: name shown in the UI
- `command`: command line template; `{{.name}}` is replaced by the parameter value,
  and `{{.global.KEY}}` by the global setting `KEY` (see below)
- `tool_parameters`: inputs rendered as form fields (`param_name` is the template
  variable, `param_label` is the field label)

### Database connection parameters

`param_type: connection` renders the parameter as a dropdown of the stored
connections (see **Connections**) instead of a text field; the value is the
connection name, so use it as `connection: "{{.db}}"` in a SQL tool. Add
`param_driver: postgres` (or `mariadb`, `mongodb`, `duckdb`, `sqlite`) to list only that
type. The tool editor has a *DB connection* type for parameters.

```yaml
tool_parameters:
  - param_name: db
    param_label: Connection
    param_type: connection
    param_driver: postgres
```

### Environment variables as parameters

A parameter can take its value from the server's environment with `param_env`:

```yaml
tool_parameters:
  - param_name: "serverIP"
    param_label: "Server Name"
    param_env: "DEFAULT_SERVER_IP"
```

If the user leaves the field blank, the value of `$DEFAULT_SERVER_IP` is used; a
typed value always wins. The form only shows `defaults to $DEFAULT_SERVER_IP`, never
the value, so it is safe for secrets. If the variable is unset or empty the run is
rejected with the usual missing-value error. Variables from a `.env` file count too.

### Environment variables in commands and scripts

- **Scripts** inherit the server's environment, so `$MY_TOKEN` works directly (and
  is the safest way to use it).
- **Commands and scripts** can also use `{{.env.NAME}}`, e.g.
  `command: "curl https://{{.env.API_HOST}}/{{.path}}"`. A variable that is not set
  stops the run with an error. `env` is a reserved name, so a parameter cannot be
  called `env`.
- Values substituted with `{{...}}` are stored in the job record (visible in
  history), so keep secrets in `$VAR` form inside scripts rather than `{{.env.X}}`.

### Multi-line scripts

Instead of `command`, a tool can define a multi-line `script`. It runs with
`<shell> -c` (`sh` by default; set `shell: bash` to change it), and its stdout and
stderr are streamed like any other tool:

```yaml
title: "Connectivity check"
shell: bash
script: |
  set -euo pipefail
  echo "Checking $serverIP from $GLOBAL_SITE_NAME"
  ping -c 3 "$serverIP"
  traceroute "$serverIP"
tool_parameters:
  - param_name: "serverIP"
    param_label: "Server Name"
    param_options: {}
```

- Use either `command` or `script`, not both.
- Tool parameters are exported as environment variables under their own name
  (when it is a valid identifier, e.g. `$serverIP`), and global settings as
  `GLOBAL_<KEY>` (key upper-cased, other characters become `_`, so `site.name`
  is `$GLOBAL_SITE_NAME`). **Prefer these over `{{...}}` substitution**, since
  values passed through the environment cannot inject shell code.
- `{{.param}}`, `{{.global.KEY}}` still work in scripts. If you use them, quote
  the value with `sh`: `ping -c 3 {{.serverIP | sh}}`.
- `timeout: 30s` (any Go duration such as `90s` or `5m`) limits how long a
  `command` or `script` may run. When it expires the process **and everything it
  started** receive SIGTERM (so a script's `trap '...' TERM` cleanup handler can
  run) and anything still alive 5 seconds later is sent SIGKILL. The output ends
  with `Error: timed out after ...` and the job is marked `failed`. There is no limit when `timeout` is omitted.
- `disable_immediate: true` turns off **Execute Immediate** for the tool (the button is disabled on the Run page and the server refuses immediate runs); it can only be queued with **Execute**. Also a checkbox in the tool editor. Default is off.
- A script's exit status decides whether the job is `complete` or `failed`.
- Scripts need the interpreter on the host (the Docker image is Debian slim and includes
  `sh` and `bash`; add other interpreters to the `apt-get install` line in the Dockerfile).

Only run Job Runner where you trust its users: it executes the configured
commands on the host with the privileges of the server process.

## Scripts in external files

Any multi-line script can live in its own file instead of inline YAML, which gives
you syntax highlighting and normal editing for `.sh`, `.sql` and `.js`
files. Use the file field that matches the type:

| Inline field | File field   |
|--------------|--------------|
| `script`     | `script_file` |
| `sql`        | `sql_file`    |
| `js`         | `js_file`     |
| `mongosh`    | `mongosh_file` |

```yaml
title: Nightly backup
script_file: scripts/backup.sh   # relative to the tools folder
shell: bash
```

- The path is relative to `./tools` (subfolders are fine). Absolute paths, `..`,
  symlinks leading outside the folder and `*.tool.yaml` files are refused. Files
  are limited to 1 MB.
- The file is **re-read every time the tool runs**, so edits take effect
  immediately. Templates (`{{.param}}`) in `script` and `sql` files work exactly
  as inline.
- Use the inline field **or** its file, never both, and only one script type per
  tool. Syntax (JS) is checked when the tool is saved; if the file later
  disappears or breaks, running the tool fails with a message naming the file.
- In the tool editor, enter the path in **Script file**; the text box is then
  ignored and the saved definition keeps only the reference. The API returns the
  file's content alongside `*_file`, and accepts that shape back unchanged.

> **Lua is no longer supported.** Tool files with `lua:` / `lua_file:`, event
> scripts with `lang: lua` and jobs queued as Lua fail with a message to migrate
> to JavaScript (`js:` / `js_file:`, `lang: js`).

## JavaScript tools

A tool can be a JavaScript script (ES2015+, via the pure-Go
[goja](https://github.com/dop251/goja)) that runs inside Job Runner, with no shell
or Node.js needed. Use a `js:` field (or the **JavaScript** type in the tool
editor); see `tools/js_files.tool.yaml`.

```yaml
title: Append to a file
js: |-
  fs.appendFile("notes/" + args.name + ".txt", args.text + "\n");
  console.log(fs.readFile("notes/" + args.name + ".txt"));
tool_parameters:
  - {param_name: name, param_label: File name}
  - {param_name: text, param_label: Text}
```

- `args.<param>` (strings) and `global.<KEY>` are available; the script is
  not a template, so parameters can never inject code.
- Output: `console.log(...)` / `print(...)` (objects print as JSON). Helpers:
  `sleep(seconds)`, `env("NAME")`.
- **File access is limited to the `./storage` folder** (created at startup).
  Paths are relative to it; `..`, absolute paths and symlinks pointing outside
  are refused. `fs.readFile(p)` (max 32 MB), `fs.writeFile(p, data)` (creates
  parent folders), `fs.appendFile(p, data)`, `fs.exists(p)`,
  `fs.stat(p)` (`{name, size, isDir, modified}`), `fs.list([dir])` (folders end
  in `/`), `fs.mkdir(p)` and `fs.remove(p)` (file or folder). Failures throw.
  `db.query` / `db.exec` reach the stored SQLite and DuckDB connections (see
  below).
- No `require`, `process` or process execution; the network only through `http`
  (see below). `timeout` stops a
  runaway script. `command`, `script`, `sql` and `js` are mutually exclusive.

## Files and databases in scripts

JavaScript tools get two extra objects, both sandboxed.

**`fs` (files):** reads and writes only inside `./storage`. Paths are relative to
it; `..`, absolute paths and symlinks pointing outside are refused. Functions
(errors throw): `fs.readFile(p)` (max 32 MB),
`fs.writeFile(p, data)` (creates parent folders), `fs.appendFile(p, data)`,
`fs.exists(p)`, `fs.stat(p)` (`name`, `size`, `isDir`, `modified`),
`fs.list([dir])` (folders end in `/`), `fs.mkdir(p)`, `fs.remove(p)`.

**`db` (SQLite and DuckDB):** use the SQLite and DuckDB connections defined on the
**Connections** page, by name.

```js
db.exec("scratch", "INSERT INTO t VALUES (?, ?)", [1, "x"]);     // rows affected
const rows = db.query("scratch", "SELECT * FROM t WHERE id > ?", [0]);
rows.forEach(r => console.log(r.id, r.name));
```

- `db.query(conn, sql [, params])` returns an array of row objects (it also runs
  `INSERT ... RETURNING`); `db.exec(conn, sql [, params])` runs INSERT, UPDATE,
  DELETE and DDL and returns the number of rows affected. Pass values as `?`
  parameters, never by building the SQL string. A NULL column is `null`.
- Only `sqlite` and `duckdb` connections are available to scripts; an unknown
  name raises an error listing the available ones. A script cannot choose a
  file: the connection decides.
- **Database files live in `./data`.** For SQLite and DuckDB connections (also
  in SQL tools) the Database field is a file name such as `scratch.db` or
  `sub/app.duckdb`, resolved inside `./data`, or `:memory:`. Absolute paths, `..`
  and symlinks leaving the folder are rejected. Existing DuckDB connections that
  used an absolute path must be edited to a file name (and the file moved into
  `./data`).
- SQLite is pure Go (no CGO). `limit`: a query returns at most 100,000 rows.

## HTTP, JSON and the environment in scripts

JavaScript scripts (tools and event scripts) can call web services. Only
`http://` and `https://` URLs work; requests time out after 30 s (or the job's
timeout, if shorter) and responses are capped at 8 MB.

- `http.get(url [, opts])` and `http.post(url, body [, opts])`. `opts` is
  `{headers: {...}, timeout: seconds}`.
  A string `body` is sent as-is; an object is sent as JSON
  (`Content-Type: application/json` unless you set one).
- The result has `status`, `ok` (2xx), `body`, `headers` (lower-case names) and
  `json()`, which decodes the body. A 404 or 500 is not an error: check `ok`.
  Network failures throw (use `try`/`catch`).
- JSON: use the built-in `JSON`.
- `env("NAME")` reads one server environment variable and `environ()` returns all
  of them as an object; `global.<KEY>` holds the global settings.

```js
const r = http.post("https://example.com/hook", {tool: "backup", ok: true},
                    {headers: {Authorization: "Bearer " + env("HOOK_TOKEN")}});
if (!r.ok) throw new Error("webhook returned " + r.status);
console.log(r.json().id);
```

## Before and after scripts

Any tool can run a script before and after its own script, in `bash` or
`js` (the **Before script** / **After script** sections of the tool editor):

```yaml
before:
  lang: js
  script: |
    console.log("starting " + tool_name + " as job " + job_id)
after:
  lang: js
  file: scripts/notify.js   # or inline `script:`; relative to the tools folder
```

| Available in the script          | bash                | JavaScript                |
|----------------------------------|---------------------|---------------------------|
| `event` (`before` or `after`)    | `$event`            | `event`                   |
| tool name (the tool's ID)        | `$tool_name`        | `tool_name`               |
| job id (`immediate-...` for an immediate run) | `$job_id` | `job_id`            |
| job status: `complete` / `failed` (**after only**; empty before) | `$job_status` | `job_status` |
| the job's parameters             | `$name`             | `args.name`               |
| global settings                  | `$GLOBAL_<KEY>`     | `global.<KEY>`            |
| environment variables            | `$NAME`             | `env("NAME")`, `environ()` |

JS event scripts also get `json`/`JSON`, `http`, `fs` and `db`. Details:

- Output is added to the job's output, each line marked `[before]` or `[after]`.
- If the before script fails, the tool does **not** run and the job fails.
- The after script always runs once the tool has run (or the before script
  failed), so it can report failures. If it fails, the error is added to the
  output but the job keeps its status.
- Each script gets the tool's `timeout` on its own. The scripts run in the same
  worker as the job and are not shown in the job API (`env` and hooks stay private).

### Before and after file scripts

SQL and MongoDB tools with [CSV output](#csv-output) can also run a script around
**each CSV file** that is created in the output folder, using `before_file:` and
`after_file:` (the **Before file script** / **After file script** sections of the
tool editor). They take the same fields as the other event scripts (`lang`,
`script` or `file`):

```yaml
csv: true
before_file:
  lang: bash
  script: |
    # check the finished data before it appears in the output folder
    [ "$file_rows" -gt 0 ] || { echo "empty result"; exit 1; }
after_file:
  lang: js
  file: scripts/upload.js
```

They get the variables above (`event` is `before_file` or `after_file`;
`job_status` is empty) plus:

| Available in the script | bash         | JavaScript       |
|-------------------------|--------------|------------------|
| file name in the output folder, e.g. `k3x9a0q.csv` | `$file_name` | `file_name` |
| path of the file (see below) | `$file_path` | `file_path`  |
| number of data rows     | `$file_rows` | `file_rows`      |

- **`before_file`** runs once a result set is complete but before the file exists in
  the output folder. `file_path` is the finished data in a hidden `.part` file, which
  the script may inspect or rewrite. If the script fails, the file is discarded and
  the job fails.
- **`after_file`** runs once the file exists; `file_path` is the file in the output
  folder. If it fails, the error is added to the output but the file and the job's
  status stay as they are. Every `after_file` script runs even if one fails.
- Output lines are marked `[before_file]` / `[after_file]`. Each script gets the
  tool's `timeout` on its own.
- Both apply to queued jobs and immediate runs, and do nothing for tools without
  `csv: true`. If a job fails later (for example on a second result set), the files it
  already created are still deleted, even though their `after_file` script ran.

### Global before and after scripts

To run a script around **every** tool (audit logging, notifications, ...), use the
**Global Hooks** page (`/hooks`), or create `global_hooks.yaml` in the tools folder
by hand. It has the same `before:` / `after:` / `before_file:` / `after_file:`
fields as a tool (`lang`, `script` or `file`) and the scripts get the same
variables:

```yaml
before:
  lang: bash
  script: echo "starting $tool_name ($job_id)" >> /var/log/jobrunr-audit.log
after:
  lang: js
  file: scripts/notify.js
```

Order: global before, tool before, the tool, tool after, global after; output is
marked `[global before]` / `[global after]`. For each CSV file the order is global
`before_file`, tool `before_file`, (file created), tool `after_file`, global
`after_file`, marked `[global before_file]` / `[global after_file]`. A failing global before script fails
the job without running the tool, and a failing after script is reported without
changing the job's status. A broken `global_hooks.yaml` (or script file) makes
new jobs fail with the reason instead of running without the scripts. The file
is read each time a job is queued, so edits apply immediately (jobs already
queued keep the scripts they were queued with). It can also be managed through
the API: `GET /api/global_hooks` and `PUT /api/global_hooks` with
`{"before": {"lang": "js", "script": "..."}, "after": {...}, "before_file": {...}, "after_file": {...}}` (an empty script
removes it).

## SQL tools (PostgreSQL, MariaDB, MongoDB, SQLite and DuckDB)

A tool can run a PostgreSQL- or MariaDB-compatible SQL script (no `psql` or
`mariadb` client needed) against a stored connection. Queries (`SELECT`,
`SHOW`, `DESCRIBE`, `EXPLAIN`, `CALL`, ...) print as a table (an HTML table in the web UI, psql-style text in the stored output and API); other statements
print their result (`INSERT 0 1` on PostgreSQL, `OK, 1 row affected` on MariaDB).

1. Add a connection under **Connections** (`/connections`): name, type
   (PostgreSQL or MariaDB; default ports 5432 / 3306), host, port,
   database, user, password, SSL mode. Passwords are stored in clear text in
   `data/jobrunr.db` (mode 0600), are never shown or returned by the API, and a
   blank password on edit keeps the stored one. They are also saved in the
   `env` of jobs that use the connection, like global settings; that is never
   exposed through the API.
   **Passwordless / OS-user login:** tick *Log in as the user the server runs as*
   to connect as the OS account Job Runner is running under, with no password
   (PostgreSQL `peer` auth, MariaDB `unix_socket` auth). Leave Host blank to use
   the local Unix socket (standard locations are searched), or set Host to a
   socket path (a socket directory for PostgreSQL, the `.sock` file for
   MariaDB). The database must have a matching role/user, e.g. MariaDB:
   `CREATE USER 'me'@'localhost' IDENTIFIED VIA unix_socket;`. This only works
   on the same machine as the server.
   **DuckDB** and **SQLite** are embedded (no server): choose the type and set
   Database to a file name inside `./data` (created if missing, e.g. `app.db`) or
   `:memory:`; host, user, password and SSL
   do not apply. Statements run in order on one connection and are split on `;`
   (standard SQL quoting). Only one process can open a DuckDB file read-write at
   a time. The DuckDB driver (not SQLite, which is pure Go) needs CGO, so build with `CGO_ENABLED=1` and a C
   toolchain (the Docker image is Debian-based for this reason; the linux
   cross-compile tasks must run on a matching host or in Docker).
2. Create a tool with the **SQL** type (or a `sql:` field in the YAML):

   ```yaml
   title: Orders for a customer
   connection: "{{.db}}"          # a stored connection name, or a {{.param}}
   sql: |-
       SELECT id, total, created_at FROM orders
       WHERE customer = {{.customer | sqlq}}
       ORDER BY created_at DESC LIMIT 20;
   tool_parameters:
     - {param_name: db, param_label: Connection, param_type: connection}   # dropdown of stored connections
     - {param_name: customer, param_label: Customer}
   ```

Insert parameters with `{{.p | sqlq}}` (quoted string literal) or
`{{.p | sqlid}}` (quoted identifier); both quote for the connection's database
(backticks on MariaDB); a bare `{{.p}}` is pasted in unquoted, so
avoid it for user input. A script with several statements is sent as one
request and runs as a single transaction: if one fails, earlier ones are rolled
back and results produced so far are still shown. On MariaDB the script is split
on `;` and the statements run in order on one connection (so `SET @x` and
temporary tables carry over), stopping at the first error; DDL commits
implicitly there, and the `DELIMITER` command is not supported (see
`tools/mariadb_list_tables.tool.yaml`). Tables show at most 1000 rows
and cells are cut at 80 characters. `timeout` works as for other tools.

### Connection password encryption

Passwords of stored connections are encrypted at rest (AES-256-GCM). The key is
`JOBRUNR_SECRET_KEY` if set, otherwise a key file `<database>.key` (mode 0600) that
is created next to the queue database on first start. Passwords saved by earlier
versions are encrypted automatically on the next start. Back the key up with the
database: without it the stored passwords cannot be decrypted and must be re-entered.

The **Connections** page has a *Password Encryption Key* card (administrators only):
*Export key* shows the key as a ready-to-use `JOBRUNR_SECRET_KEY=...` line, and
*Generate new key (rekey)* replaces the key and re-encrypts every stored password
(any previously exported key is then obsolete). While `JOBRUNR_SECRET_KEY` is set it
takes precedence, and rekeying is disabled; change the variable and restart instead.

### CSV output

Set `csv: true` on a SQL/MongoDB tool (or tick **Also save results as CSV** in the
tool editor) to also keep the results as CSV. Each result set is written **in full**
(not cut at 1000 rows or 80 characters; `NULL` is an empty field) as
`output/<job number>.csv` on the server, with a second result set in
`<job number>_2.csv` and so on. Files are only kept for successful jobs, and are
deleted with the job when history is pruned. Scripts can run before and after each
file is created; see [Before and after file scripts](#before-and-after-file-scripts).

- **Web UI:** when the job finishes, **Download CSV** buttons appear under its output,
  for both **Execute** and **Execute Immediate** (immediate runs are saved as
  `output/immediate-<random>.csv` and removed after the retention period).
- **API:** `GET /api/jobs/:id/csv` downloads the result (`?result=2` for the second
  result set). It answers `404` when the job has no CSV, `409` while it is still
  running. `GET /api/jobs/:id` lists the saved files in `csv_files`.
  ```sh
  curl -OJ localhost:8089/api/jobs/k3x9a0q/csv
  ```
- Text cells that start with `=`, `+`, `-` or `@` (other than plain numbers) get a
  leading `'` so spreadsheets show them instead of evaluating them as formulas.
- MongoDB results hold every document in memory while the file is written, since the
  column set is only known at the end.
- The **Output Files** page (`/files`) is a simple file manager for the `output/` folder:
  it lists the files (newest first, with size and modified time), filters by name,
  downloads a file, or deletes it after a confirmation. Subfolders, hidden files,
  symlinks and in-progress `.part` files are never shown or touched. Deleting a file
  does not change the job, whose download link then answers "file not found".
- Like job output, CSV downloads are not behind a login, and the file name is the
  (random) job number.

### MongoDB aggregation pipelines

Add a connection of type **MongoDB** (host, port 27017, database, optional user
and password, and the *Auth database* that holds the user, default `admin`),
then create a **SQL**-type tool whose script is JSON:

```yaml
title: Orders per customer
connection: "{{.db}}"
sql: |-
    {
      "collection": "orders",
      "pipeline": [
        {"$match": {"customer": {{.customer | sqlq}}}},
        {"$group": {"_id": "$customer", "orders": {"$sum": 1}, "total": {"$sum": "$total"}}}
      ]
    }
```

The script is an object with `collection`, `pipeline` (the aggregation stages),
and optionally `database` (otherwise the connection's database). Values use
MongoDB extended JSON, so `{"$oid": "..."}` and `{"$date": "2026-01-02T00:00:00Z"}`
work. Results print as a table whose columns are the top-level fields of the
documents (nested values show as JSON, missing fields as `NULL`, up to 1000
documents); a pipeline ending in `$out`/`$merge` prints `OK, 0 documents`.
`{{.p | sqlq}}` (and `jsonq`) insert a safely quoted JSON string. OS-user login
is not available for MongoDB. See `tools/mongodb_orders_per_customer.tool.yaml`.

## mongosh tools

A tool can run a full [MongoDB Shell](https://www.mongodb.com/docs/mongodb-shell/) (`mongosh`)
script against a stored MongoDB connection, for what the single-collection pipelines of the
SQL type cannot do: administrative commands, index creation, `find`/`updateMany`/`bulkWrite`
workflows over several collections, `rs.status()`, `db.stats()` and so on.

```yaml
title: "mongosh - Count documents in a collection"
connection: "{{.db}}"
mongosh: |
    const name = process.env.collection;
    print(`${name}: ${db.getCollection(name).countDocuments({})} document(s)`);
tool_parameters:
  - param_name: db
    param_label: MongoDB connection
    param_type: connection
    param_driver: mongodb
    param_options: {}
  - param_name: collection
    param_label: Collection
    param_options: {}
```

(see `tools/mongosh_example.tool.yaml`). In the tool editor choose the **mongosh** type.

- **Fields:** `mongosh` (inline script) or `mongosh_file` (a file in `./tools`, re-read on every run),
  plus `connection`, `timeout` and `tool_parameters` as for other tools. It cannot be combined with
  `command`, `script`, `sql` or `js`. `mongosh` is a tool type only: it is **not** a language for
  `before`/`after`/`before_file`/`after_file` or global hooks (those stay `bash` and `js`, and
  can still wrap a mongosh tool).
- **MongoDB connections only.** `connection` is a stored MongoDB connection name or a template such
  as `{{.db}}`. A stored connection of another type is refused when the tool is saved (Web UI and
  `/api/tool_files`) and again, before `mongosh` starts, when it runs. On `param_type: connection`
  parameters `param_driver` must be `mongodb`; an empty value becomes `mongodb`, and the editor and
  the Run page only offer MongoDB connections.
- **Parameters.** Read them from `process.env.<param>` and global settings from
  `process.env.GLOBAL_<KEY>`: values are data, so they cannot alter the script. Go templates also work:
  `{{.param | jsonq}}` inserts a JSON/JavaScript string literal (a bare `{{.param}}` is pasted as text),
  and `{{.global.KEY}}` / `{{.env.VAR}}` are available. `param_env` defaults apply.
- **Running.** The script is written to a private temporary `.js` file and run as
  `mongosh <uri> --quiet [--tls ...] --file <tmp>`; stdout and stderr stream into the job output in order,
  a non-zero exit status fails the job, the `timeout` stops it (and its children), and the
  temporary file is removed. `db` is the connection's database. Use `print()`, `printjson()` or
  `console.log()` for output (`--file` does not echo expression values). Works for **Execute**,
  scheduled runs and **Execute Immediate**, with the usual before/after scripts.
- **Credentials.** The connection URI (`mongodb://user:password@host:port/database?authSource=...`) is built
  when the job runs, from the encrypted stored connection, and is not part of the job's command or
  output (the password is also blanked from anything `mongosh` prints). The connection details are not
  handed to the script's environment, and `/api/jobs` never returns them. Like any process
  arguments, the URI is visible to other users of the server through `ps` while `mongosh` runs.
  The SSL mode maps to `require` = `--tls --tlsAllowInvalidCertificates`, `verify-ca` / `verify-full` =
  `--tls`, `disable` or empty = no TLS; `authSource` defaults to `admin`.
- **Atlas, SRV and replica sets.** Set the connection's **Host** to a whole URI such as
  `mongodb+srv://cluster0.abc.mongodb.net` or `mongodb://a:27017,b:27017/?replicaSet=rs0`. The
  connection's user, password, database and auth database fill in whatever the URI leaves out (credentials
  inside the URI win). (SQL tools with a MongoDB connection still need a plain host name.)
- **The `mongosh` program.** It must be installed on the server. Set `JOBRUNR_MONGOSH_BIN` (or `--mongosh-bin`,
  or `mongosh_bin` in the config file) to its path; otherwise `mongosh` is looked up on `PATH`. The Docker
  image installs it. A missing binary fails the job with an error that says so.

## Authentication and roles

Authentication is configured on the **Authentication** page (admin only) and stored in the job
database. There are three types:

| Type | Sign-in |
|---|---|
| **None** (default) | No sign-in. Everyone has full administrator access, including running arbitrary scripts. Only use this on a trusted network. |
| **Shared static passwords** | One password per role (admin, operator, optional viewer), stored as bcrypt hashes. Users sign in with just the password. |
| **OpenID Connect** | Single sign-on with the authorization-code flow and PKCE (S256), state and nonce checks. |

What each type accepts:

| Type | Web UI | API (`Authorization` header) | Roles come from |
|---|---|---|---|
| **None** | open | open | everyone is `admin` |
| **Static passwords** | password form at `/login` (session cookie) | `Basic` with the role's password (user name ignored) | which password was used |
| **OpenID Connect** | single sign-on redirect (session cookie) | `Bearer` JWT from the provider | the configured role claim |

Bearer tokens are refused unless OIDC is on, and Basic passwords unless static mode is on. A tool's own submission
password (`X-Tool-Password`) lets a caller without a login submit that one tool (not needed in `none` mode). Switch types on the **Authentication** page, or
seed one with `JOBRUNR_AUTH_MODE` on first start (see *Bootstrap and recovery*).

Roles (each includes the ones below it):

| Role | Can |
|---|---|
| `admin` | Everything: tools, connections, global hooks, settings, authentication |
| `operator` | Submit jobs, view history, manage output files |
| `viewer` | View history and job output only |

Sessions are server-side (random token in an `HttpOnly`, `SameSite=Lax` cookie, `Secure` over HTTPS) and last 12 hours.
State-changing requests with a session need the session's CSRF token (the UI sends it automatically) and, if
the browser sends an `Origin` header, it must be this server. Failed logins are throttled per address.
Every job records who queued it in `submitted_by`, shown in the history and returned by the API.

**OpenID Connect settings.** Enter the issuer URL and press **Discover**: the endpoints are read from
`<issuer>/.well-known/openid-configuration` and can still be edited. Register the shown redirect URL
(`<public url>/oidc/callback`) with your provider. Role mapping:

| Setting | Meaning |
|---|---|
| `ROLE_TYPE` | The claim holding the user's roles, e.g. `roles` or `groups`. A dotted path reaches nested claims (`realm_access.roles`). The ID token is checked first, then the userinfo endpoint. |
| `ROLE_ADMIN` / `ROLE_OPERATOR` / `ROLE_VIEWER` | The claim value(s) that grant each role (comma separated for several). The highest matching role wins; a user with none cannot sign in. |

**API credentials.** `POST /api/jobs` accepts any one of:

- a **JWT** (`Authorization: Bearer <token>`, OIDC mode; issuer, signature, expiry and audience are checked, the audience defaults to the client ID, and the role claim must map to operator or admin),
- the **operator** (or admin) **password** (`Authorization: Basic`, any user name, static mode),
- the tool's own **submission password** (`X-Tool-Password`), which only allows submitting that tool.

The other API endpoints need the role shown in the table above with a bearer token or Basic password.
Operators and admins do not need a tool's submission password.

**Bootstrap and recovery.** On the first start the settings are seeded from `JOBRUNR_AUTH_MODE`
(`none`, `static` or `oidc`), `JOBRUNR_AUTH_ADMIN_PASSWORD`, `JOBRUNR_AUTH_OPERATOR_PASSWORD`,
`JOBRUNR_AUTH_VIEWER_PASSWORD` (plain text, hashed on import, or an existing bcrypt hash) and
`JOBRUNR_OIDC_ISSUER`, `_CLIENT_ID`, `_CLIENT_SECRET`, `_REDIRECT_URL`, `_SCOPES`, `_AUDIENCE`,
`_ALLOW_HS256` (accept HS256 tokens signed with the client secret, 32+ characters), `_ROLE_TYPE`, `_ROLE_ADMIN`, `_ROLE_OPERATOR`, `_ROLE_VIEWER`. After that the values stored from the web UI win.
Behind a reverse proxy set `JOBRUNR_PUBLIC_URL` (e.g. `https://jobs.example.com`) so redirect URLs, Secure cookies and
the origin check use the public address. If you lock yourself out, stop the server and run
`jobrunr auth reset`, which turns authentication off.

Provider walkthroughs: [authentik](docs/AUTHENTIK_SETUP.md), [Dex](docs/DEX_SETUP.md). Submitting jobs from
scripts and CI is described in [docs/JOB_SUBMIT_API.md](docs/JOB_SUBMIT_API.md).

## Security

Job Runner executes commands, scripts and SQL on the host, so treat access to it like shell access.

**Before exposing it**

- Authentication is **off by default** and everyone is then an administrator. Turn on static passwords or OpenID Connect
  (see above) before the server is reachable by anyone you do not fully trust.
- Serve it over HTTPS (a reverse proxy is fine) and set `JOBRUNR_PUBLIC_URL`, so cookies are marked `Secure` and redirect
  and origin checks use the public address.
- Run it as an unprivileged user. Tools run with that user's permissions; use the least-privileged database accounts for
  stored connections.
- Only `admin` can create or edit tools, connections, hooks, settings and authentication, which is the same as being
  able to run arbitrary commands. Give `operator` only to people who may run the existing tools, and `viewer` to
  those who just need to read history and output.
- Any route that has no explicit access rule requires `admin` (the access table fails closed).

**Secrets and where they live**

| Secret | Stored as |
|---|---|
| Static login passwords, tool submission passwords | bcrypt hashes |
| Stored connection passwords | AES-256-GCM encrypted; the key is outside the database (see *Connection password encryption*) |
| OIDC client secret | Plain text in the database (it must be sent to the provider) |
| Sessions | Server-side, random token in an `HttpOnly`, `SameSite=Lax` cookie, 12 hours |

- The database and the key file are created with mode `0600`. Anyone who can read the data folder can read the
  OIDC client secret, and with the key file also the connection passwords, so keep both out of backups that are less
  protected than the server, and back the key up separately from the database.
- Passwords are never shown again in the UI or returned by the API; connections only report whether one is set.
- `.env` and `jobrunr.*` config files may hold secrets and are git-ignored; the key file (`*.db.key`) is too.
- Rotate the connection key from the Connections page (*Generate new key*), and change the OIDC client secret at the
  provider if you suspect the database was copied.

**Request protection**

- State-changing requests made with a session need the session's CSRF token and a matching `Origin`.
- Failed logins are throttled per address.
- OIDC uses the authorization-code flow with PKCE, state and nonce; tokens used for the API are checked for issuer,
  signature, expiry and audience.
- Every job records who submitted it (`submitted_by`).

**Writing safe tools**

- Quote parameters you put into commands and queries: `{{.p | sh}}` in shell commands, `{{.p | sqlq}}` (values) and
  `{{.p | sqlid}}` (identifiers) in SQL, `jsonq` in MongoDB pipelines.
- Protect sensitive tools with a submission password, and prefer connection parameters (`param_type: connection`) over
  typing credentials into a job.

If you lock yourself out, stop the server and run `jobrunr auth reset`, which turns authentication off.

## Queued jobs

Besides **Execute Immediate** (runs right away and streams its output to the page),
the **Execute** button puts the job on a persistent queue and returns a random
7-character base36 job number (e.g. `k3x9a0q`). Open it from the link, from the
**History** page, or by typing the number into the navbar's **Job #** box (or
going to `/jobs/<number>`): the stored output is replayed and then streamed live
until the job finishes.

- Jobs are taken in order by a pool of workers (default 4 at a time). Set the
  `JOBRUNR_WORKERS` environment variable (or `--workers`) to change it; `1` runs jobs strictly one
  after another.
- Jobs and their output are stored in a BoltDB file at `data/jobrunr.db`
  (create `data/` on a volume if you run in Docker and want it to persist).
- **Scheduling:** on the Run page, **Execute** can start the job later: pick a
  date and time in **Run at** (your local time), or enter hours and/or minutes
  under **or in**. The job shows as `scheduled` until then, survives restarts, and
  then joins the queue like any other job. A time in the past runs immediately.
  **Execute Immediate** ignores the schedule.
- A job that was running when the server stopped is marked `failed` on restart;
  jobs still waiting in the queue run after restart.

The **History** page lists past jobs (newest first) with status, duration and a
filter box, refreshes automatically, and **View output** jumps to the Tools page
and replays that job's output.

**Pruning:** finished jobs (and their output) are deleted automatically once they
are older than 30 days; the check runs at startup and then hourly. Set
`JOBRUNR_RETENTION_DAYS` (or `--retention-days`) to change the age, or `0` to keep everything. Pending
and running jobs are never pruned.

## Global settings

The **Settings** page manages global key/value pairs (add, edit, delete). They
are stored in the same BoltDB file as the queue (`data/jobrunr.db`). Keys may use
letters, digits, `_`, `-` and `.` (up to 128 characters); values may be up to
4096 characters. Values are stored and shown in plain text, so don't keep
secrets there.

Settings can be used in any tool command under `.global`, for example
`command: "ping -c 3 {{.global.SERVER_IP}}"`. For keys containing `-` or `.` use
`{{index .global "my-key"}}`. A command that references a missing parameter or
setting is not run: the user gets an error instead. `global` is a reserved name,
so a tool parameter cannot be called `global`.

## External editors (localhost only)

Editing a long shell, JavaScript or SQL script in a browser textarea is awkward. When
Job Runner is opened **directly on localhost** (for example `http://localhost:8089`), every
script editor gets an **Edit Script** button that opens the script in an editor installed on
that machine: the tool editor's **Script**, **JavaScript** and **SQL** boxes, the
**Script file** field, the four event scripts (before, before file, after file, after) and the
same four on the **Global Hooks** page.

- **Inline scripts** are written to a private temporary file (`0600`, with `.sh`, `.js` or `.sql`
  so the editor highlights it), the editor is started and waited for, and the saved text is put
  back into the textarea (unsaved edits in the rest of the form are kept; remember to **Save**).
  The temporary file is always removed.
- **Script files:** when the script file field is filled in, that file in `./tools` is opened
  instead (and created empty if it does not exist yet). Paths that leave `./tools` are refused.
- **Editors** are managed under **Settings > External Editors**: add, edit and delete entries
  (ID, name, command, arguments, and mode), see whether each program is found on `PATH`, and pick
  a **default editor**. With a default, **Edit Script** opens it immediately and the caret
  beside the button picks another one; without one, a dialog asks which editor to use. They are
  stored in their own bucket in `data/jobrunr.db`, so they are never `{{.global.*}}` or
  `$GLOBAL_*` variables.
- **Seeded editors** (added on first start only, so deleting one sticks): `nvim-qt`
  (Graphical NeoVim, `--nofork`), `nvim` (Text Mode NeoVim), `vim` (Text Mode Vim), `gvim`
  (Graphical Vim, `--nofork`) and `code` (Visual Studio Code, `--wait`).
- **Graphical** editors must stay in the foreground until closed (`--wait`, `--nofork`). **Terminal**
  editors run inside a terminal window started by the **terminal launcher** (a command with
  `{script}` standing for the script that runs the editor; empty uses the OS default such as
  `open -a Terminal {script}` on macOS or `x-terminal-emulator -e {script}` on Linux).
- Editors are started with an explicit argument list (never through a shell), and a request can
  only name a configured editor, never an arbitrary command.

**Restrictions.** The buttons, the External Editors card and every launch/management request
are refused (`403`) unless all of these hold: the TCP peer is a loopback address, the `Host`
header is `localhost`, `127.0.0.1` or `::1`, no reverse-proxy header is present
(`X-Forwarded-For`, `X-Forwarded-Host`, `X-Forwarded-Proto`, `Forwarded`, `X-Real-IP`), and
`JOBRUNR_PUBLIC_URL` is empty or a loopback URL. Set `JOBRUNR_DISABLE_EXTERNAL_EDITOR=true`
(or `--disable-external-editor`) to turn the feature off even on localhost. The routes need the
**administrator** role when authentication is on.

REST (same restrictions): `GET /api/editors`, `PUT /api/editors/:id` (`{"name","command","args","mode"}`),
`DELETE /api/editors/:id`, `PUT /api/editor_settings` (`{"default","terminal"}`) and
`POST /api/editors/launch` (`{"editor","kind":"inline"|"file","content","lang","file"}`, answers
`{"content":"..."}` once the editor is closed).

## Web UI routes

The UI is plain server-rendered pages; htmx swaps fragments and Server-Sent
Events stream output.

| Route | Page |
|---|---|
| `/` | Job history (auto-refreshing, filterable) |
| `/run` | Pick a tool, fill in parameters, **Execute** (queue) or **Execute Immediate** |
| `/jobs/:id` | A job's details and live/replayed output (`/jobs/:id/stream` is the SSE feed) |
| `/settings` | Global settings (inline edit) and, on localhost, External Editors |
| `/connections` | Stored PostgreSQL/MariaDB/MongoDB/SQLite/DuckDB connections for SQL tools |
| `/tools`, `/tools/new`, `/tools/:name/edit` | Tool file editor (command or multi-line script) |
| `/files` | Output folder file manager (list, download, delete) |

Output keeps whitespace and `|` characters intact (psql-style tables), and stdout
and stderr are shown together in the order the program wrote them.

## API

The JSON API (for scripts) is separate from the UI routes above.

| Endpoint | Description |
|---|---|
| `GET /api/available_tools` | List of configured tools |
| `GET /api/selected_tool/:tool` | Definition for one tool |
| `POST /api/jobs` | Queue a job: `{"tool":"RUN_PING","args":{...}}` returns `{"job_id":"..."}`. To schedule it add either `"run_at":"2026-12-25T09:30:00Z"` (RFC 3339) or `"delay_hours"` / `"delay_minutes"` (not both); the job then has status `scheduled` and a `run_at`. If the tool has a submission password, send it as `X-Tool-Password` (see below). With authentication on, send a bearer token or the operator password instead (see [Authentication](#authentication-and-roles)) |
| `GET /api/jobs/:id/csv` | Download a SQL/MongoDB job's result as CSV (`?result=N`; needs `csv: true` on the tool) |
| `GET /api/jobs/:id/output` | Stored output so far: `{"job_id","status","done","lines":[...]}` |
| `GET /api/jobs?limit=100` | Job history, newest first (default 100, max 1000) |
| `GET /api/jobs/:id` | Job status and metadata |
| `GET /api/settings` | List global settings |
| `PUT /api/settings/:key` | Create or update a setting: `{"value":"..."}` |
| `DELETE /api/settings/:key` | Delete a setting |
| `GET /api/connections` | List stored connections (no passwords) |
| `PUT /api/connections/:name` | Create or update: `{"host","port","database","user","password","sslmode"}` |
| `DELETE /api/connections/:name` | Delete a connection |

### Submitting jobs over the API

```sh
# submit (optionally delayed; add -H 'X-Tool-Password: ...' for a protected tool)
curl -s localhost:8089/api/jobs -H 'Content-Type: application/json' \
  -d '{"tool":"RUN_PING","args":{"serverIP":"1.1.1.1","pingCount":"3"},"delay_minutes":5}'
# -> {"job_id":"k3x9a0q","status":"scheduled","run_at":"..."}

# poll status and fetch output
curl -s localhost:8089/api/jobs/k3x9a0q
curl -s localhost:8089/api/jobs/k3x9a0q/output
```

**Tool submission passwords.** A tool can require a password to be run at all. Set
it in the tool editor (**Submission password**; leave it blank on later edits to keep
it, tick **Remove the password** to clear it). It is stored as a bcrypt hash in the
tool's YAML file (`submit_password_hash`), and is never returned by the API or shown
in the editor. It is enforced for **Execute**, **Execute Immediate** (the Run page
shows a **Tool password** field once a protected tool is selected) and
`POST /api/jobs`, where you send it in the `X-Tool-Password` header or a
`"tool_password"` field; a missing or wrong password gets `401`. Saving a tool through
`PUT /api/tool_files/:name` keeps its password, but the API cannot set or remove it.
Don't hand-edit `submit_password_hash`; deleting that line removes the password.

Limits to be aware of: the password only controls who can **run** a tool. The
web UI has no login (anyone can see any job's output by its number), and anyone who
can edit tool files can change or remove the password. Run Job Runner on a trusted
network or behind a reverse proxy that authenticates users. There is no rate
limiting on password attempts (bcrypt makes each guess slow).

## Project layout

```
main.go                     Entry point (calls cmd.Execute)
cmd/                        cobra CLI: serve (default), config; flags bound to viper
app/web/                    HTML UI: *.templ templates, handlers, SSE, static/ assets (embedded)
app/backend/                JSON API, tool manager (tool files, rendering)
app/jsrun/                  Embedded JavaScript interpreter for js tools
app/httpx/                  HTTP client behind the http object of JS scripts
app/storefs/                Sandboxed ./storage file access shared by JS scripts
app/scriptdb/               SQLite/DuckDB access for JS scripts
app/queue/                  BoltDB-backed job queue, worker, settings, external editors, watch
app/extedit/                Local editor launching for scripts (localhost only)
app/config/                 viper configuration (flags, env, .env, config file)
app/persistence/            Special folders (data, tools, ...)
data/                       BoltDB database (created at runtime)
output/                     CSV results of SQL/MongoDB jobs (created at runtime)
tools/                      Tool definitions (YAML)
Taskfile.yml                Build, dev and Docker tasks
jobrunr.example.yaml        Example config file
.env.example                Example environment file
Dockerfile                  Multi-stage, multi-arch image
```
