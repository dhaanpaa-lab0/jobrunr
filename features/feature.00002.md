# Add `mongosh` Tool Script Type

## UI Types

- [x] **Web UI (templ + htmx + Alpine.js)** — Add a **mongosh** tool type option, MongoDB-filtered connection field, `mongosh` script editor panel, external `mongosh_file` support, and `mongosh` badge in the Tool Files list (`app/web/tools.templ`, `app/web/handlers_tools.go`, `app/web/view.go`, `app/web/connections.templ`). Leave event script (`before`, `after`, `before_file`, `after_file`) and Global Hooks language dropdowns unchanged (`bash` and `js` only).
- [x] **REST / JSON API** — Accept and return `mongosh` and `mongosh_file` (alongside `connection` and `tool_parameters`) on `/api/tool_files` and `/api/selected_tool/:tool`, while rejecting non-MongoDB connections and rejecting `mongosh` as a hook language on `/api/global_hooks` and tool event scripts.
- [x] **YAML Configuration Files** — Add `mongosh` and `mongosh_file` fields to `*.tool.yaml` tool definitions (mutually exclusive with `command`, `script`, `sql`, and `js`), and add an example `mongosh` tool under `tools/`.
- [ ] **CLI** — No CLI changes required unless a configurable binary path flag (e.g., `--mongosh-bin`) is desired (see Open Questions).

## Summary

Add a new primary tool script type — `mongosh` — to Job Runner for executing MongoDB Shell (`mongosh`) scripts against a stored MongoDB connection. `mongosh` is strictly a standalone tool type alongside `command`, `script`, `sql`, and `js`; it is **not** available as a `before`, `after`, `before_file`, `after_file`, or global event script language. `mongosh` tools support inline scripts (`mongosh`) and external script files (`mongosh_file`), full tool parameter support (including `connection` parameters), queuing, scheduling, immediate execution, timeouts, and existing `bash`/`js` before/after hooks, while strictly enforcing that only stored `mongodb` connections may be used.

## Motivation

Job Runner's existing MongoDB support under the `sql` tool type (`app/sqlrun/mongo.go`) is limited to single-collection aggregation pipelines expressed as Extended JSON (`{"collection": "...", "pipeline": [...]}`). Many routine MongoDB operations — such as administrative commands, index creation, multi-collection JavaScript workflows, `find`/`updateMany`/`bulkWrite` scripts, or diagnostic helpers (`rs.status()`, `db.stats()`) — require the full `mongosh` runtime. Without a dedicated `mongosh` tool type, users have to fall back to generic shell `script` tools and manually manage MongoDB hosts, ports, TLS flags, and credentials outside Job Runner's encrypted connection store. A first-class `mongosh` tool type reuses stored encrypted MongoDB connections, enforces driver compatibility, and exposes tool parameters consistently across the Web UI and API.

## Requirements

### 1. Tool Schema, Validation & External Files (`app/backend/toolmanager`)
- Add `Mongosh string` (`yaml:"mongosh,omitempty" json:"mongosh,omitempty"`) and `MongoshFile string` (`yaml:"mongosh_file,omitempty" json:"mongosh_file,omitempty"`) to `Tool` in `app/backend/toolmanager/tool_structs.go`.
- Add `app/backend/toolmanager/mongosh.go` with `(t *Tool) IsMongosh() bool` (`strings.TrimSpace(t.Mongosh) != ""`) and `(t *Tool) RenderMongosh(args map[string]any, globals map[string]string, resolve ConnectionResolver) (Rendered, error)`.
- Register `{&t.Mongosh, &t.MongoshFile, "mongosh_file"}` in `Tool.externalRefs()` (`app/backend/toolmanager/external.go`) so external scripts relative to `./tools` are loaded, validated, and re-read on each run just like `script_file`, `sql_file`, and `js_file`.
- Update `validate()` (`app/backend/toolmanager/tool_files.go`) and `Tool.Render()` (`app/backend/toolmanager/tool_structs.go`):
  - Normalize `\r\n` to `\n` in `t.Mongosh`.
  - Reject any tool that combines `mongosh` / `mongosh_file` with `command`, `script` / `script_file`, `sql` / `sql_file`, or `js` / `js_file`.
  - Require `t.Connection` to be non-empty for `mongosh` tools (either a stored MongoDB connection name or a template such as `{{.db}}`).
  - Clear fields that do not apply to `mongosh` tools (`script`, `shell`, `sql`, `js`, `csv`).
  - Update `Tool.Render()` so calling it directly on a `mongosh` tool returns a clear error directing callers to `RenderMongosh`, matching `IsSQL()`.
- Do **not** add `mongosh` to `EventScript` (`before`, `after`, `before_file`, `after_file`) or `GlobalHooks`. `EventScript.check()` (`app/backend/toolmanager/hooks.go`) must continue to accept only `bash` and `js`.

### 2. MongoDB-Only Connection Enforcement
- **Render / execution validation (`RenderMongosh`)**:
  - Render `t.Connection` with `args` (after applying `withEnvDefaults`) and `globals`, and resolve it via `ConnectionResolver` (reporting a friendly error if the connection does not exist).
  - Inspect the resolved connection via `sqlrun.ConnFromEnv(env)` and verify that its normalized driver equals `sqlrun.DriverMongoDB` (`"mongodb"`).
  - If the resolved connection uses any other driver (`postgres`, `mariadb`, `sqlite`, `duckdb`), fail with a clear validation error (e.g., `mongosh tools can only use MongoDB connections (connection %q uses %s)`).
- **Tool parameter & definition validation (`validate`)**:
  - On a `mongosh` tool, any `tool_parameters` entry with `param_type: connection` must only allow MongoDB connections: reject any `param_driver` other than `"mongodb"`, and require (or automatically constrain) `param_driver` to `"mongodb"` so the Run UI never presents non-MongoDB connections.
  - Ensure connection-type enforcement applies consistently across Web UI submissions, REST API (`POST /api/tool_files`, `PUT /api/tool_files/:name`, `POST /api/jobs`), and direct YAML files loaded from `./tools`.

### 3. Parameter & Template Support
- Support all standard `tool_parameters` features on `mongosh` tools: free-text inputs, fixed dropdown `param_options`, `param_env` defaults (`withEnvDefaults`), and `param_type: connection` (`param_driver: mongodb`).
- Render the `mongosh` script with `renderTemplateFuncs` using `args`, `globals` (`{{.global.KEY}}`), and `env` (`{{.env.VAR}}`), supporting `{{.param | jsonq}}` for safe JavaScript/JSON string literal insertion alongside bare `{{.param}}`.
- Export valid-identifier parameter values (`<param_name>=<value>`) and global settings (`GLOBAL_<KEY>=<value>`) into the job's execution environment so scripts can also read parameters safely via `process.env.<param_name>` and `process.env.GLOBAL_<KEY>` without template interpolation.

### 4. Queue & Subprocess Execution (`app/queue`, `app/backend`)
- Define `const ShellMongosh = "@mongosh"` in `app/queue/queue.go`.
- In `app/backend/jobs.go` (`renderMain`), dispatch `tool.IsMongosh()` to `tool.RenderMongosh(args, globals, ...)` using the same stored-connection resolver as `RenderSQL`, so connection credentials travel via `Job.Env` (which is omitted by `Job.Public()` and never exposed to API or UI clients).
- Implement `mongosh` execution for both queued jobs (`Queue.run` in `app/queue/queue.go`) and immediate runs (`streamCommand` in `app/backend/routes.go`) via a shared executor (e.g., `ExecMongosh` invoked from `ExecInProcess` or a dedicated process builder):
  - Reconstruct the `sqlrun.Conn` from `env` (`sqlrun.ConnFromEnv`) and double-check `conn.Driver == sqlrun.DriverMongoDB`.
  - Build the `mongosh` invocation from `conn`:
    - Target host, port (default `27017`), and database.
    - Authentication when `conn.User != ""`: username, password, and `authSource` (default `"admin"`). Pass credentials safely so passwords are not printed to job output or logs and avoid leaking secrets in `Job.Command`.
    - TLS flags mapped from `conn.SSLMode`: `require` enables TLS without certificate verification (`--tls --tlsAllowInvalidCertificates`); `verify-ca` and `verify-full` enable TLS with verification (`--tls`); `disable`/empty uses no TLS.
    - Use `--quiet` (to suppress the interactive banner) and pass the rendered script reliably (e.g., via a temporary `.js` file with `--file` that is removed after execution, or via stdin) so multi-line scripts and large scripts work cleanly.
  - Attach the non-secret parameter/global env vars to the `mongosh` subprocess, apply `configureProcess(cmd)` for process-group cleanup, merge `stdout` and `stderr` onto a single pipe, stream output line-by-line, and enforce `ctx` / `Timeout`.
  - Return a clear error if the `mongosh` binary cannot be found on `PATH`, if the process times out, or if `mongosh` exits with a non-zero status.
  - Preserve full support for `before` and `after` event scripts (in `bash` or `js`) around `mongosh` jobs. Keep SQL HTML table formatting (`newOutputRenderer`) scoped strictly to `ShellSQL`.

### 5. Web UI (`app/web`)
- Update `app/web/tools.templ` (and regenerate `app/web/tools_templ.go`):
  - Extend `ToolForm` with `Mongosh string`, `MongoConnections []string`, and document `"mongosh"` as a valid `Mode`.
  - Render a `mongosh` badge (e.g., `<span class="badge bg-success me-1">mongosh</span>`) and script summary in `ToolsPage` when `f.Mongosh != ""`.
  - Add a **mongosh** radio button (`id="tf-mode-mongosh"`, `value="mongosh"`) to the Tool Type button group in `ToolFormPage`.
  - Add an `x-show="mode === 'mongosh'"` section containing:
    - A **Connection** field (`name="connection"`, `x-bind:required="mode === 'mongosh'"`, `list="tf-mongo-conn-list"`) whose `<datalist>` lists **only stored MongoDB connections**, with help text noting MongoDB-only connections and `{{.param}}` usage. Ensure SQL and mongosh inputs do not conflict on the `connection` form field name when submitting (e.g., disable the inactive input with `x-bind:disabled` or share a single connection field whose datalist switches by mode).
    - A monospace `<textarea>` (`id="tf-mongosh"`, `name="mongosh"`, `data-tab-indent`, `x-bind:required="mode === 'mongosh' && !file"`) with help text describing `mongosh` execution, `{{.param | jsonq}}` / `process.env.<param>` parameter access, and MongoDB-only connections.
  - Keep the **Script file (optional)** field visible for `mode === 'mongosh'` and update its help text to mention `mongosh_file`.
  - In the Parameters editor, when `mode === 'mongosh'` and a parameter has `type === 'connection'`, default/restrict the driver dropdown to `mongodb` so users cannot accidentally select another database driver.
  - Keep `eventScriptField` unchanged (only `(none)`, `bash`, `js`).
- Update `app/web/handlers_tools.go`:
  - Add `case "mongosh":` in `toolFromForm` to populate `t.Mongosh` / `t.MongoshFile` and `t.Connection`.
  - Populate `f.MongoConnections` in `withConnections` by filtering `ListConnections()` to `sqlrun.DriverMongoDB`.
- Update `app/web/view.go`:
  - Update `formFromToolFile` to detect `has(tf.Mongosh, tf.MongoshFile)`, set `f.Mode = "mongosh"`, `f.Mongosh`, `f.File`, and `f.Connection`, and clear `f.Mongosh` when `f.File != ""`.
- Update `app/web/connections.templ` (and regenerate `app/web/connections_templ.go`):
  - Update introductory text to note that stored MongoDB connections are used by both SQL and `mongosh` tools.

### 6. Example Tool, Documentation & Tests
- Add a sample tool under `tools/` (e.g., `tools/mongosh_example.tool.yaml`) demonstrating a `mongosh` script with a MongoDB connection picker parameter (`param_type: connection`, `param_driver: mongodb`) and a user parameter.
- Update `README.md` to document the `mongosh` tool type, YAML fields (`mongosh`, `mongosh_file`, `connection`), MongoDB-only connection restriction, parameter access, and the `mongosh` CLI prerequisite.
- Add unit and handler tests covering:
  - `toolmanager`: validation (mutual exclusivity, required connection, external `mongosh_file`, rejecting non-MongoDB `param_driver`, rejecting `mongosh` in hooks), rendering (`RenderMongosh` with templates, `jsonq`, `withEnvDefaults`, env export, and rejecting PostgreSQL/MariaDB/SQLite/DuckDB connections).
  - `queue` / `backend`: executing a `mongosh` job (using a fake/stub `mongosh` script in tests), verifying connection flags/env, stdout/stderr streaming, timeout cancellation, and missing-binary error reporting.
  - `web`: creating, editing, listing, and rendering forms for `mongosh` tools, verifying only MongoDB connections appear in the `mongosh` connection suggestions and non-MongoDB connections are rejected.

## Acceptance Criteria

- [ ] A tool file with `mongosh` (inline) or `mongosh_file` (external path inside `./tools`) and a stored MongoDB `connection` (literal or `{{.param}}`) validates, saves, and loads cleanly via YAML, the Web UI, and `/api/tool_files`.
- [ ] Combining `mongosh` / `mongosh_file` with `command`, `script`, `sql`, or `js` is rejected with a validation error (4xx).
- [ ] Configuring `lang: mongosh` in `before`, `after`, `before_file`, `after_file`, or `tools/global_hooks.yaml` is rejected with a validation error; event script language dropdowns in the Web UI show only `(none)`, `bash`, and `js`.
- [ ] Running a `mongosh` tool against a stored `postgres`, `mariadb`, `sqlite`, or `duckdb` connection (whether hardcoded or passed via a parameter) is rejected with a clear error before `mongosh` is invoked.
- [ ] In the Tool Editor UI, selecting **mongosh** displays the MongoDB-only connection suggestions, the `mongosh` script editor, and the optional script file field; the Tools list renders a `mongosh` badge.
- [ ] Parameters on a `mongosh` tool work for both template rendering (`{{.param}}`, `{{.param | jsonq}}`, `{{.global.KEY}}`) and environment access (`process.env.<param>`, `process.env.GLOBAL_<KEY>`), and `connection` parameters on `mongosh` tools only offer MongoDB connections on the Run page.
- [ ] Both **Execute** (queued/scheduled) and **Execute Immediate** stream `mongosh` stdout/stderr live, enforce configured tool `timeout`, run configured `bash`/`js` before/after hooks, and never expose connection passwords via `/api/jobs` or job output.
- [ ] `templ generate`, `go build ./...`, and `go test ./...` all pass cleanly.

## Open Questions

1. **Parameter access mechanism**: Should `mongosh` scripts support *both* Go template interpolation (`{{.param}}` / `{{.param | jsonq}}`) and `process.env.<param>` / `process.env.GLOBAL_<KEY>` (mirroring shell `script` tools), or prefer only one of the two (e.g., environment variables only so user input can never alter JS syntax, like embedded `js` tools)? prefer process.env.<param> based mechanism 
2. **Save-time validation for static connections & empty `param_driver`**:
   - If a `mongosh` tool specifies a hardcoded connection name (e.g., `connection: my_pg_db`, no `{{...}}`), should the server validate that it is a `mongodb` connection at *save time* (in Web/API handlers) as well as at run time, or only at run time? both
   - If a `mongosh` tool defines a `param_type: connection` parameter with `param_driver` left blank, should validation automatically default it to `mongodb` or reject it with an error requiring `param_driver: mongodb`? both
3. **Credential passing & script delivery to `mongosh`**:
   - Should the rendered script be executed via a temporary `.js` file (`mongosh --quiet --file <tmp>`) or piped via stdin (`mongosh --quiet --nodb` / `mongosh <uri> --quiet --file -`)? temp
   - To avoid exposing the MongoDB password in process argument lists (`ps`), should credentials be passed via `mongosh`'s `--password` flag, a `mongodb://` URI, or an environment-fed mechanism (e.g., `mongosh` reading a temporary config/env or `--eval` connect)? uri
4. **Configurable `mongosh` binary & Docker image**:
   - Should the `mongosh` executable path be configurable via `JOBRUNR_MONGOSH_BIN` / `--mongosh-bin` (defaulting to `mongosh` on `PATH`), or always look up `mongosh` on `PATH`? configurable and then fallback to PATH
   - Should `Dockerfile` be updated to install `mongosh`, or leave `mongosh` as an optional host/image dependency documented in `README.md`? install mongosh
5. **SRV / URI connection strings**: Are Job Runner's existing `Connection` fields (`host`, `port`, `database`, `user`, `password`, `auth_source`, `sslmode`) sufficient for `mongosh`, or is support for `mongodb+srv://` / Atlas URIs also needed as part of this feature? uris are needed