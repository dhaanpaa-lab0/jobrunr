# Localhost External Editor Support for Scripts

## UI Types

- [x] **Web UI (templ + htmx + Alpine.js)** — Add an **External Editors** configuration section (list management + default editor selector) under Global Settings (`app/web/settings.templ`, `app/web/handlers_settings.go`), and add an **Edit Script** button (plus an editor-picker dialog when no default is set) next to every script editor in the Tool Editor and Global Hooks pages (`app/web/tools.templ`, `app/web/hooks.templ`, `app/web/static/app.js`), shown only when accessed directly on `localhost`.
- [x] **REST / JSON API** — Add localhost-gated, admin-only endpoints to list/manage configured external editors and the default editor, and to launch an external editor session for inline script content or an external `./tools` script file.
- [ ] **YAML Configuration Files** — No changes to `*.tool.yaml` or `tools/global_hooks.yaml` schemas; optional `jobrunr.yaml` flag to explicitly disable external editors is covered under Open Questions.
- [ ] **CLI** — No CLI subcommands required (optional `--disable-external-editor` flag is covered under Open Questions).

## Summary

Add external editor support for authoring Job Runner scripts whenever Job Runner is running directly on `localhost` (and strictly disabled when accessed remotely or behind a reverse proxy). Anywhere a script can be edited in the Web UI—tool inline scripts (`script`, `js`, `sql`), optional external script files, per-tool event scripts (`before`, `before_file`, `after_file`, `after`), and Global Hooks—display an **Edit Script** button that spawns a local editor on the host machine. Administrators can manage the list of available editors and select a default editor on the Global Settings page (`/settings`), pre-seeded with `nvim-qt` (Graphical NeoVim), `nvim` (Text Mode NeoVim), `vim` (Text Mode Vim), `gvim` (Graphical Vim), and `code` (Visual Studio Code). Clicking **Edit Script** launches the default editor immediately when one is selected, or prompts the user to choose an editor from the configured list otherwise.

## Motivation

Editing non-trivial shell, JavaScript, SQL, or event hook scripts inside browser `<textarea>` inputs lacks syntax highlighting, linting, language servers, multi-cursor editing, and preferred editor keybindings. When developers run Job Runner locally on their own workstation, they already have desktop or terminal editors installed. Providing a one-click path from every script editor in the Web UI to a configured local editor makes script authoring faster and less error-prone, while restricting the capability strictly to direct `localhost` requests prevents remote users or reverse-proxied deployments from attempting to spawn local GUI/terminal processes on the server.

## Requirements

### 1. Localhost-Only Guard & Reverse Proxy Exclusion
- External editor launching must only be available when Job Runner is accessed directly on `localhost` and **not** operating behind a reverse proxy.
- Implement a server-side check (e.g., `isDirectLocalhost(c *fiber.Ctx) bool`) evaluated on every UI render and every launch request:
  - Deny if `config.PublicURL()` (`JOBRUNR_PUBLIC_URL` / `public_url`) is configured to a non-loopback URL.
  - Deny if any reverse-proxy forwarding header is present (`X-Forwarded-For`, `X-Forwarded-Host`, `X-Forwarded-Proto`, `Forwarded`, `X-Real-IP`).
  - Require the peer TCP IP (`c.IP()`) to be a loopback address (`127.0.0.1` or `::1`).
  - Require the request `Host` header (ignoring port) to be a loopback host (`localhost`, `127.0.0.1`, or `::1`).
- Never rely solely on hiding UI controls:
  - When `isDirectLocalhost` is false, omit **Edit Script** buttons from rendered HTML templates.
  - Any POST/API request to spawn an external editor from a non-localhost or proxied request must fail closed with `403 Forbidden` and a clear explanation.
- Enforce `auth.RoleAdmin` (plus existing CSRF and same-origin protections when authentication is enabled) for all editor configuration and launch routes in `app/auth/policy.go`.

### 2. Editor Configuration Storage & Default Seeding (`app/queue`)
- Persist external editor configuration in BoltDB (`data/jobrunr.db`) in a dedicated bucket (e.g., `editors`) rather than `bucketSettings`, so editor definitions are never exposed as `{{.global.KEY}}` template variables or `$GLOBAL_*` job environment variables.
- Model each editor entry with:
  - `ID` (unique identifier, e.g., `nvim-qt`, `nvim`, `vim`, `gvim`, `code`)
  - `Name` (human-readable label, e.g., `Graphical NeoVim`)
  - `Command` (executable name or absolute path, e.g., `nvim-qt`)
  - `Args` (optional default CLI arguments, e.g., `--wait` or `--nofork`)
  - `Mode` (`graphical` or `terminal`, distinguishing GUI applications from text-mode editors that require a terminal window)
- Persist the selected `DefaultEditor` ID (`""` when no default is chosen).
- Automatically seed the following editors on first initialization (idempotently, only when the editors configuration has not yet been initialized so subsequent user edits or deletions are preserved):

  | ID | Display Name | Command | Mode |
  | --- | --- | --- | --- |
  | `nvim-qt` | Graphical NeoVim | `nvim-qt` | `graphical` |
  | `nvim` | Text Mode NeoVim | `nvim` | `terminal` |
  | `vim` | Text Mode Vim | `vim` | `terminal` |
  | `gvim` | Graphical Vim | `gvim` | `graphical` |
  | `code` | Visual Studio Code | `code` | `graphical` |

- Validate editor entries on save (non-empty unique ID, non-empty display name and command, valid mode).
- If the currently selected default editor is deleted, automatically clear `DefaultEditor` to `""`.

### 3. Global Settings Web UI (`app/web/settings.templ`, `app/web/handlers_settings.go`)
- Add an **External Editors** card on the `/settings` page alongside the existing **Global Settings** card.
- Allow administrators to:
  - View the list of configured editors (command/ID, display name, mode/arguments, and default status).
  - Add a new editor entry.
  - Edit an existing editor entry.
  - Delete an editor entry (with confirmation).
  - Select a **Default Editor** or clear the default back to `(None — prompt each time)`.
- Use the existing htmx partial-swap and `#flash` validation error patterns used by the Global Settings table.

### 4. Script Editor Buttons & Selection Flow (`app/web/tools.templ`, `app/web/hooks.templ`, `app/web/static/app.js`)
- Render an **Edit Script** button anywhere a script is edited when `isDirectLocalhost` is true:
  - **Tool Editor (`/tools/new`, `/tools/:name/edit` in `app/web/tools.templ`)**:
    - Shell **Script** textarea (`#tf-script`)
    - **JavaScript** textarea (`#tf-js`)
    - **SQL** textarea (`#tf-sql`)
    - Optional external **Script file** field (`#tf-file`)
    - Per-tool event scripts via `eventScriptField`: `before`, `onfile` (Before file), `afterfile` (After file), and `after` (covering both inline textareas and optional `*_file` inputs)
  - **Global Hooks (`/hooks` in `app/web/hooks.templ`)**:
    - Global `before`, `onfile`, `afterfile`, and `after` event scripts (automatically enabled through the shared `eventScriptField` component)
- Click behavior:
  - If a **default editor** is configured: immediately invoke the backend launch endpoint with that editor.
  - If **no default editor** is configured: open an editor-selection dialog/modal listing the configured editors (displaying name and command) so the user selects which editor to launch.
  - Show clear in-progress feedback while the editor is open (preventing duplicate concurrent launches on the same field) and surface any errors (e.g., editor binary not found on `PATH`, missing file, non-zero exit) in `#flash`.
- Inline script round-trip:
  - Send the textarea's current unsaved value along with a language/extension hint (`.sh`, `.js`, `.sql`, etc.) so the editor applies syntax highlighting.
  - Upon completion, write the modified content back into the target `<textarea>` and dispatch an `input` event so Alpine/form state stays synchronized without discarding unsaved changes in other form fields.
- External script file editing:
  - When editing a referenced external script file (`script_file`, `sql_file`, `js_file`, `*_file`), resolve the path strictly inside `./tools` (using the same path-containment rules as `app/backend/toolmanager/external.go` to block directory traversal) and open that file in the external editor.

### 5. Editor Process Spawning & Lifecycle (`app/backend`, `app/web`)
- Add localhost-only, Admin-protected routes for editor management and launching (e.g., `/settings/editors...` and `/tools/edit-external` or `/api/editors...`).
- Spawn external editors directly with `exec.Command` and explicit argument slices (never interpolating user input into a shell command string).
- For inline scripts:
  - Create a secure temporary file (`0600` permissions) with an extension matching the script language (e.g., `.sh`, `.js`, `.sql`), write the current textarea contents, launch the selected editor pointing at that file, read back the updated contents when editing finishes, and always remove the temporary file on exit (`defer os.Remove`).
- Handle both editor modes cleanly:
  - **Graphical editors** (`nvim-qt`, `gvim`, `code`): launch with appropriate wait/foreground flags (e.g., `code --wait`, `gvim --nofork`, `nvim-qt --nofork`) so the backend knows when editing finishes.
  - **Text-mode editors** (`nvim`, `vim`): launch inside a local terminal emulator so the user gets an interactive terminal window (see Open Questions for terminal detection/configuration).
- Validate that the chosen editor ID exists in the persisted configuration (never accept arbitrary executable paths in the launch request payload) and verify the executable exists via `exec.LookPath` before spawning, returning an actionable error if not found.

### 6. Tests & Documentation
- Add automated tests covering:
  - Localhost / reverse-proxy detection (loopback direct allowed; non-loopback IP, non-localhost `Host`, `X-Forwarded-*` / `Forwarded` / `X-Real-IP` headers, and non-local `JOBRUNR_PUBLIC_URL` all rejected).
  - First-boot seeding of the 5 editors, idempotency across restarts, CRUD validation, and default-editor clearing on delete.
  - External editor launch handler using a mock/stub editor script (verifying temp file creation with language extension, content round-trip back to caller, temp file cleanup, `./tools` path-traversal rejection, arbitrary-command rejection, and `403 Forbidden` when proxied/remote).
  - Web UI template/handler tests confirming **Edit Script** buttons appear on Tool Editor and Global Hooks pages on direct localhost and are hidden when proxied/remote, and that `/settings` renders the External Editors UI.
- Update `README.md` to document localhost external editor support, seeded editors, Global Settings configuration, and reverse-proxy restrictions.

## Acceptance Criteria

- [ ] On a fresh database, the External Editors list is seeded with `nvim-qt` (Graphical NeoVim), `nvim` (Text Mode NeoVim), `vim` (Text Mode Vim), `gvim` (Graphical Vim), and `code` (Visual Studio Code), and seeding does not re-add deleted entries on subsequent restarts.
- [ ] Under `/settings`, an administrator can add, edit, and delete configured external editors and select (or clear) a default editor; editor definitions do not appear in `$GLOBAL_*` or `{{.global.*}}` job variables.
- [ ] When accessed directly on `localhost` (without proxy headers or non-local `JOBRUNR_PUBLIC_URL`), an **Edit Script** button is displayed on every script field in Tool Editor (`script`, `js`, `sql`, optional script file, and all 4 event scripts) and Global Hooks (all 4 event scripts).
- [ ] Clicking **Edit Script** when a default editor is configured immediately spawns that editor; clicking **Edit Script** when no default is configured prompts the user to choose from the configured editors first.
- [ ] Editing an inline script in the external editor updates the corresponding `<textarea>` in the Web UI with the saved content and leaves no temporary files behind; editing an external `*_file` path opens the file inside `./tools` and rejects paths escaping `./tools`.
- [ ] When accessed via a non-loopback address, a non-localhost `Host`, reverse-proxy headers (`X-Forwarded-*`, `Forwarded`, `X-Real-IP`), or with a remote `JOBRUNR_PUBLIC_URL`, **Edit Script** buttons are not rendered and launch requests are rejected with `403 Forbidden`.
- [ ] Non-admin users (when authentication is enabled) cannot modify editor settings or invoke editor launch endpoints (`403 Forbidden`).
- [ ] `templ generate`, `go build ./...`, and `go test ./...` all pass cleanly.

## Open Questions

1. **Spawning text-mode editors (`nvim`, `vim`)**: Because Job Runner runs as an HTTP server without an interactive foreground TTY per request, how should terminal editors be launched? Lets use Option A
   - Option A: Add a configurable **Terminal Launcher** setting under External Editors with OS-specific auto-detected defaults (e.g., `Terminal.app` via `open`/`osascript` on macOS, `x-terminal-emulator` / `gnome-terminal` / `alacritty` / `kitty` / `xterm` on Linux, `wt` / `cmd` on Windows).
   - Option B: Let each editor's command/arguments specify its own terminal wrapper directly (e.g., `xterm -e nvim {file}`), seeded with OS-appropriate defaults.
2. **Syncing inline edits back to the browser**: Option A
   - Option A: **Wait-on-exit** — run editors with wait/foreground flags (`code --wait`, `gvim --nofork`, `nvim-qt --nofork`) and return the updated script to the `<textarea>` once the editor closes.
   - Option B: **Live file-watch** — stream saved changes back to the `<textarea>` via SSE/polling while the editor stays open, with an explicit "Done editing" cleanup or idle timeout.
3. **Editing external script files (`*_file`)**: When a tool or hook has an external file path populated (e.g., `scripts/backup.sh` in `#tf-file` or `before_file`), should clicking **Edit Script** open that file in `./tools` directly (and optionally create it if it does not exist yet), while using a temporary file round-trip whenever the file field is blank? Yes
4. **One-off editor choice when a default is set**: When a default editor is selected, should **Edit Script** be a single button that always runs the default, or a split button (primary click runs the default; small dropdown caret lets you pick another configured editor for that session)? split button
5. **Settings UI visibility behind a reverse proxy**: When Job Runner is accessed behind a reverse proxy or from a remote host, should the **External Editors** configuration card on `/settings` be hidden completely, or displayed with a notice stating external editing is disabled outside direct localhost sessions? no
6. **Settings conveniences**: Should the External Editors card on `/settings` include (a) a status badge showing whether each editor binary is currently found on `PATH`, (b) a "Reset to seeded defaults" button, and/or (c) customizable CLI argument templates per editor? a
7. **Explicit disable flag & `JOBRUNR_PUBLIC_URL` behavior**:
   - Should any non-empty `JOBRUNR_PUBLIC_URL` pointing to a non-loopback host disable external editor support server-wide? yes
   - Should we also provide an explicit config/CLI toggle (e.g., `JOBRUNR_DISABLE_EXTERNAL_EDITOR` / `--disable-external-editor`) so operators can turn external editor spawning off even on localhost? yes
