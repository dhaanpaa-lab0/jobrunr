# Remove Support for Lua-Based Tools

## UI Types

- [x] **Web UI (templ + htmx + Alpine.js)** — Remove the Lua tool type option, Lua script editor panel, Lua badges in the tool list, Lua option in event script/global hook language selectors, and Lua references in form help text (`app/web/tools.templ`, `app/web/connections.templ`, `app/web/handlers_tools.go`, `app/web/view.go`).
- [x] **REST / JSON API** — Stop accepting `lua`, `lua_file`, and `lang: "lua"` in tool file (`/api/tool_files`) and global hook (`/api/global_hooks`) endpoints.
- [x] **YAML Configuration Files** — Remove `lua` and `lua_file` tool fields from `*.tool.yaml` schemas, remove `lang: lua` from tool and global hook definitions, and remove or migrate bundled Lua sample tools in `tools/`.
- [ ] **CLI** — No CLI flags or subcommands require changes.

## Summary

Remove all support for Lua-based tools (and, pending confirmation, Lua-based event scripts/hooks) from Job Runner. This includes deleting the embedded `gopher-lua` runtime (`app/luarun`), removing Lua execution paths from the job queue and tool manager, removing Lua fields and controls from the Web UI and REST API, cleaning up bundled Lua example tools, updating documentation, and removing the `github.com/yuin/gopher-lua` dependency.

## Motivation

Job Runner already supports embedded JavaScript (`app/jsrun`) with the same sandboxed helpers (`args`, `global`, `env`, `fs`, `db`, `http`, JSON) alongside shell scripts, commands, and SQL tools. Maintaining a second embedded scripting runtime in Lua duplicates execution paths, validation logic, UI controls, tests, documentation, and third-party dependencies (`gopher-lua`) without providing distinct capabilities. Removing Lua simplifies the codebase, shrinks the dependency surface, and focuses embedded scripting on a single language (JavaScript).

## Requirements

### 1. Remove Embedded Lua Runtime & Dependency
- Delete the `app/luarun/` package (`luarun.go`, `extras.go`, `luarun_test.go`, and any unused fixture subdirectories inside `app/luarun/`).
- Remove `github.com/yuin/gopher-lua` from `go.mod` and `go.sum` (via `go mod tidy`).

### 2. Remove Queue Execution Support
- In `app/queue/queue.go`, remove `ShellLua` (`"@lua"`), `ExecLua`, the `app/luarun` import, and the `ShellLua` branch from `ExecInProcess`.
- In `app/queue/hooks.go`, remove `HookLua` (`"lua"`), the `app/luarun` import, and the `HookLua` branch from `RunHook`.
- Update `app/queue/hooks_test.go` to remove Lua hook test cases while keeping bash and JavaScript coverage intact.

### 3. Remove Backend & Tool Manager Support
- Delete `app/backend/toolmanager/lua.go` and `app/backend/toolmanager/lua_test.go`.
- In `app/backend/toolmanager/tool_structs.go`, remove the `Lua` (`lua`) and `LuaFile` (`lua_file`) fields from `Tool` and remove the `t.IsLua()` dispatch in `Render`.
- In `app/backend/toolmanager/external.go`, remove the `lua_file` entry from external script resolution and update `external_test.go` to cover external file resolution and syntax validation using another supported type (e.g., JavaScript).
- In `app/backend/toolmanager/tool_files.go`, remove the `app/luarun` import, Lua newline normalization, Lua validation and syntax checks (`luarun.Check`), and Lua references in validation error messages.
- In `app/backend/toolmanager/js.go` and `js_test.go`, remove `IsLua()` checks and Lua mentions from error messages and tests.
- In `app/backend/toolmanager/hooks.go`, `global_hooks.go`, and `hooks_test.go`, remove `HookLua` validation, `IsLua()` checks in `UsesEmbeddedScripts`, and update validation error messages to allow only `bash` or `js`.
- In `app/backend/jobs.go`, remove `tool.IsLua()` checks and update comments to reference JavaScript tools only.

### 4. Update Web UI
- In `app/web/tools.templ` (and regenerate `app/web/tools_templ.go`):
  - Remove `Lua` from `ToolForm` and update `Mode` comments (`"command"`, `"script"`, `"sql"`, or `"js"`).
  - Remove the `lua` badge branch from `ToolsPage`.
  - Remove the **Lua** radio button (`tf-mode-lua`) and the `x-show="mode === 'lua'"` script editor and help text from `ToolFormPage`.
  - Remove `lua_file` from the external script file help text.
  - Remove `"lua"` from the `eventScriptField` language `<select>` options (used by both the Tool Editor and Global Hooks pages) and update its help text to describe JavaScript and bash only.
- In `app/web/connections.templ` (and regenerate `app/web/connections_templ.go`), update help text from "Lua/JavaScript tools" to "JavaScript tools".
- In `app/web/handlers_tools.go`, remove the `case "lua":` branch when parsing tool form submissions.
- In `app/web/view.go`, remove `tf.Lua` and `tf.LuaFile` handling in `formFromToolFile`.
- In `app/web/web_test.go`, remove or migrate Lua tool and Lua hook tests so external file handling and hook syntax validation remain tested via JavaScript.

### 5. Retain Shared Script Helpers & Clean Up Comments
- Keep `app/httpx/`, `app/storefs/`, `app/scriptdb/`, and `app/persistence/` fully functional for JavaScript tools and event scripts, updating doc comments to remove references to Lua.

### 6. Remove / Update Sample Tools & Documentation
- Delete Lua example tools and scripts:
  - `tools/lua_hello.tool.yaml`
  - `tools/lua_files_db.tool.yaml`
  - `tools/lua_external.tool.yaml`
  - `tools/scripts/countdown.lua`
- Update `tools/event_scripts.tool.yaml` so its `before` hook no longer uses `lang: lua` (migrate to `bash` or `js`).
- Update `README.md` and `docs/database-script-parameters.md` to remove Lua tool/hook sections, examples, and architecture references.

## Acceptance Criteria

- [ ] `app/luarun/` no longer exists and `github.com/yuin/gopher-lua` is absent from `go.mod` and `go.sum`.
- [ ] `templ generate` produces clean templates with no Lua references in `app/web/tools_templ.go` or `app/web/connections_templ.go`.
- [ ] The Tool Editor UI displays only **Command**, **Script**, **SQL**, and **JavaScript** tool types; the Tools list does not render Lua badges.
- [ ] Event script language dropdowns on both the Tool Editor and Global Hooks pages list only `(none)`, `bash`, and `js`.
- [ ] Submitting a tool or hook with `mode=lua`, `lua`, `lua_file`, or `lang: lua` via the Web UI or REST API is rejected with a validation error (4xx).
- [ ] Existing Command, Script, SQL, and JavaScript tools—including JavaScript `fs`, `db`, `http`, `JSON`, external `js_file` scripts, and `bash`/`js` before/after/file hooks—continue to work without regression.
- [ ] All bundled example tools under `tools/` load and validate cleanly with no Lua files remaining.
- [ ] `go test ./...` passes completely and `go build ./...` succeeds with zero references to `luarun` or `gopher-lua`.
- [ ] `README.md` and `docs/database-script-parameters.md` accurately reflect that JavaScript is the sole embedded scripting language.

## Open Questions

1. **Event scripts / hooks scope**: Confirm whether Lua should also be removed from per-tool event scripts (`before`, `after`, `before_file`, `after_file`) and `tools/global_hooks.yaml`. Removing `app/luarun` and `gopher-lua` requires removing Lua hook support as well. Yes lets do that
2. **Legacy tool files & persisted jobs**: How should existing user-created `.tool.yaml` files that still contain `lua:` or `lua_file:` keys, or previously queued/scheduled jobs in `data/jobrunr.db` with `Shell: "@lua"` or `Lang: "lua"`, behave after upgrade? Option B
   - Option A: Standard rejection (unknown YAML fields ignored, resulting in a missing-command validation error; queued `@lua` jobs fail at execution with an unsupported-shell error).
   - Option B: Explicit migration error message stating that Lua tool support has been removed and suggesting migration to JavaScript.
3. **Sample event script migration**: In `tools/event_scripts.tool.yaml`, should the `before` hook be rewritten in `bash` or `js` (since the `after` hook is already `js`)? JS
4. **Historical documentation**: Should `docs/ANALYSIS.md` also have Lua references scrubbed, or be left untouched as a historical snapshot? Historical
