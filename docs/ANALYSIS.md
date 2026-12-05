# Requirements Analysis

Technical review of Job Runner (`jobrunr`) against the target requirements.
Reviewed 2026-12-05 against the working tree on `main` (including uncommitted changes).

**Verification performed:** `go build ./...`, `go vet ./...` and `go test ./...` all pass.
A release build was started with no config: the binary is 91 MB and used about 24 MB RSS idle.
`GET /` and `GET /tools` both returned `200` with no credentials.

## Summary

The execution engine is largely there. The product around it is not.

| # | Requirement | Status |
|---|---|---|
| 1 | Run containerized | Mostly met |
| 2 | Shell scripts and declarative exports | Met |
| 3 | Multiple users via OIDC | **Not started** |
| 4 | Request form to submit new requests | Partial |
| 5 | MariaDB, DuckDB, PostgreSQL, SQLite, MongoDB | Met |
| 6 | On-demand and scheduled tasks | Partial |
| 7 | Low-resource ARM VM | Likely met, unmeasured |
| 8 | JS and Lua in addition to SQL and shell | Met |
| 9 | Global before/after hook scripts | Met |
| 10 | Per-job before/after hook scripts | Met |
| 11 | Simple install on a 1-2 GB VPS or container | Mostly met |

Roughly 7 of 11 are met or nearly met. Three are partial or missing (3, 4, 6).
Requirement 3 is also a **security blocker**: the app currently has no authentication at all.

---

## 1. Runs containerized — Mostly met

**Evidence**
- A multi-stage `Dockerfile` builds natively per architecture (amd64 and arm64) on `golang:bookworm`.
  It ships on `debian:bookworm-slim`.
- `README.docker.md` covers buildx multi-arch builds, env vars, a config file, compose and volumes.
- Config comes from flags, `JOBRUNR_*` env vars, `.env` or a YAML file, so it suits 12-factor deployment.

**Gaps**
- The container runs as **root**. There is no `USER` directive.
- There is no `HEALTHCHECK` and no health endpoint such as `/healthz`.
- There is no `VOLUME` declaration. `data/` (the BoltDB file) and `output/` are lost unless the operator mounts them.
- `README.docker.md` mentions a "justfile" but the project uses Task.
- The image installs `iperf3`, `traceroute` and `ping`, which is legacy tooling from the original purpose.
  It lacks `psql`, `mariadb` and `mongosh` clients, which are not needed because the drivers are built in.
- There is no `docker-compose.yml` in the repo, only a snippet in the docs.
- The Dockerfile has not been built or run in this review.

**Effort to close:** small, about half a day. Add a non-root user, a health endpoint, `VOLUME`, and a compose file.

## 2. Shell scripts and declarative exports — Met

**Evidence**
- Tools are declarative `*.tool.yaml` files. They support `command` (templated) and multi-line `script`
  with a selectable `shell`, parameters, env-sourced defaults, `timeout` and `script_file`.
- Tool parameters are passed to scripts as environment variables, which is the safe pattern against injection.
- SQL and MongoDB tools have `csv: true`, which writes declarative CSV exports to `output/`.
  A file manager is at `/files` and `GET /api/jobs/:id/csv` serves the export.
- Mongo aggregation pipelines are declared in the tool file.

**Gaps**
- "Declarative exports" is ambiguous. CSV is the only export format.
  If you need JSON, XLSX, or delivery to S3, email or SFTP, none of that exists.
- MongoDB CSV export holds all documents in memory while writing. This matters on a small VM.

## 3. Multiple users using OIDC — Not started (blocker)

**Evidence**
- A search for `oidc`, `oauth`, `openid`, session, login and RBAC finds nothing in the Go code or the docs.
- There is **no authentication middleware**. `routes.go` and `web.go` register every route unprotected.
- The server listens on `":" + port`, which is all interfaces.
- The only access control is the optional per-tool *submission password*. It is a bcrypt hash in the tool's YAML,
  and it only gates running that tool.

**Why this is serious.** Any network-reachable client can currently do all of the following without logging in:
- Create or edit tools (`/tools`, `PUT /api/tool_files/:name`). A tool is an arbitrary shell, Lua or JS definition,
  so this is **unauthenticated remote code execution**.
- Read and write connection records. The README says passwords are stored in clear text.
- Read every job's output and edit global hooks and settings.

The product must not be exposed beyond localhost until this is fixed.

**What is needed**
- OIDC authorization-code flow with PKCE. The `coreos/go-oidc` and `golang.org/x/oauth2` libraries would do.
  Config would be issuer, client ID/secret, redirect URL and scopes.
- A server-side session (a signed cookie or a BoltDB-backed store) and CSRF protection on the htmx mutations.
- A user identity attached to each job, as `submitted_by`. This is also needed for the request form and for audit.
- Roles, mapped from OIDC claims or groups. A minimum viable set is `admin` (tools, connections, hooks, settings),
  `operator` (run tools) and `viewer` (history).
  Today a tool author and a tool runner are the same person.
- API authentication, either bearer tokens or OIDC access-token validation. The JSON API is currently open.
- Per-tool visibility. Per-user filtering of history is also likely wanted.
- A decision about the existing submission passwords: keep them as a secondary gate, or retire them.

**Effort:** large, about 1-2 weeks including role enforcement on every route, tests and docs.
It is the highest-priority item.

## 4. Request form to submit new requests — Partial

**Evidence**
- `/run` is a form generated from a tool's parameters. It lets a user pick a tool, fill in values and submit.
  It supports Execute (queued), Execute Immediate and a schedule.
- `POST /api/jobs` is the programmatic equivalent.

**Gaps**
- The wording "submit **new** requests" suggests a workflow, not just a run button.
  Such a workflow would have requesters who file a request, an approver who accepts it, then execution.
  Nothing like that exists: no request or approval state, no approver role, no notification.
- Without user identity (requirement 3), there is no "who asked".
- The form is auto-generated and has no field types beyond text, connection and env defaults.
  There is no validation, select lists, descriptions or required/optional flags.

**Clarify with stakeholders:** is the form a self-service "run this tool" screen, or a request and approval queue?
The first is mostly done. The second is a new feature that depends on requirement 3.

## 5. MariaDB, DuckDB, PostgreSQL, SQLite, MongoDB — Met

**Evidence**
- Each has a driver and a runner: `sqlrun/mariadb.go`, `duckdb.go`, `sqlite.go`, `mongo.go` and a Postgres path
  through `pgx`.
- Stored named connections are available at `/connections`, selectable as a `connection` parameter type
  filterable by driver.
- Results render as HTML tables in the UI and as psql-style text in stored output.
- Example tools exist for each engine, and `sqlrun` tests pass.
- SQLite uses the pure-Go `modernc.org/sqlite` driver, so it needs no CGO.

**Gaps**
- Connection passwords are stored in **clear text** in BoltDB. At minimum, encrypt them at rest with a key from the environment.
- Postgres and MariaDB integration tests need live servers, so they probably do not run in CI.
  Unit tests pass here, but coverage against real databases was not confirmed.
- SQL tools are not read-only by default. Per-connection read-only enforcement would be wise
  once multiple users exist.

## 6. On-demand and scheduled tasks — Partial

**Evidence**
- On-demand runs work: queued, or immediate with streaming output.
- **One-shot** scheduling works. A job takes `run_at` or a delay, shows as `scheduled`,
  survives restarts, then joins the queue.
- There are a persistent BoltDB queue, a configurable worker pool, retention pruning,
  and restart recovery that marks running jobs as failed.

**Gaps**
- There is **no recurring schedule**. A search for cron, recurrence and repeat finds nothing outside one-shot `run_at`.
  Most uses of the word "scheduled tasks" mean cron-style recurrence, for example nightly reports.
- Without it, the tool needs an external cron to call `POST /api/jobs`.
- To add it: a schedule entity (cron expression, tool, args, enabled, owner, timezone), a ticker or
  `robfig/cron`, missed-run policy after downtime, overlap policy (skip or queue), and a UI page for schedules.
- Jobs killed by a restart are marked failed and not retried. There is no retry policy.

**Effort:** medium, about 3-5 days.

## 7. Low-resource ARM VM — Likely met, unmeasured

**Evidence**
- Idle RSS was about 24 MB. The app is a single static-ish Go binary with embedded assets.
- linux/arm64 targets exist in both the Taskfile and the Dockerfile.
- BoltDB is embedded, so no external database is needed.
- The default worker count is 4.

**Concerns**
- The binary is **91 MB**. It bundles DuckDB (CGO), goja, gopher-lua, mongo, pgx, mysql and SQLite.
- DuckDB's default memory limit is about 80% of system RAM and it uses all cores.
  On a 1 GB VM a query can drive the box into OOM. Set `memory_limit` and `threads` explicitly,
  configurable in settings. Nothing in `duckdb.go` sets them.
- Mongo CSV export and the 100,000-row SQL cap both buffer in memory.
- Four concurrent workers running heavy scripts, plus an SSE connection per viewer, have not been load-tested.
- **Nothing here has been run on ARM.** CGO cross-compilation for arm64 needs a C toolchain.
  The Dockerfile avoids that by building natively under buildx or QEMU, which is slow but works.

**Recommendation:** run a 1 GB arm64 VM, execute a DuckDB query over a large CSV, and record peak RSS.
Add DuckDB memory and thread limits. Consider a build tag that excludes DuckDB for the smallest footprint.

## 8. JS and Lua scripts in addition to SQL and shell — Met

**Evidence**
- Lua uses `gopher-lua` (`luarun/`) and JS uses `goja` (`jsrun/`).
  Both are selected with `lua`, `js`, `lua_file` or `js_file`, or from files under the tools folder.
- Scripts get `json`, `http` (`httpx`), `fs` (`storefs`), `db` (`scriptdb`), env access, tool args and global settings.
- Scripts honor the tool timeout and can sleep without ignoring cancellation.
- Each runtime has tests and the whole suite passes.
- A shared `tools.txt` documents the script API.

**Gaps**
- There is no isolation. Scripts can reach the filesystem, network and database through the built-ins.
  That is acceptable only once access is limited to trusted tool authors (requirement 3).
- No memory limit applies to either interpreter, so a runaway script can use all RAM before the timeout fires.

## 9. Global hook scripts — Met

**Evidence**
- `toolmanager/global_hooks.go` and `queue/hooks.go` run before and after every job.
- Hooks are configured in `global_hooks.yaml`, on the `/hooks` page or through `GET/PUT /api/global_hooks`.
- They can be bash, Lua or JS, inline or from a file.
- Order is: global before, tool before, tool, tool after, global after.
- A failing before hook fails the job. The after hook always runs and receives `job_status`, which suits reporting.
- Output is tagged `[global before]` and `[global after]`.
- Hooks are snapshotted when the job is queued, and a broken config fails new jobs closed.
- Unit tests exist (`hooks_test.go`).

**Gaps**
- A snapshot at queue time means a job scheduled for next week uses the hooks from today.
  That may or may not be desired. Document it, or add an option.
- Hooks receive status but not duration, row counts or the job output. A reporting hook would likely want these.

## 10. Per-job hook scripts — Met

**Evidence**
- A tool's YAML takes `before:` and `after:` blocks with the same languages and variables as global hooks,
  and the tool editor has sections for them.
- A failing before hook stops the tool. The after hook always runs.
- Each hook gets the tool's `timeout` on its own.

**Gaps**
- Nothing significant. Hooks run inside the worker, so a slow hook holds a worker slot.

## 11. Simple install on a 1-2 GB VPS or container — Mostly met

**Evidence**
- It ships as one binary plus a `tools/` folder, with embedded assets and an embedded database.
  There is no Node build and no external services.
- `task package` produces per-platform folders.
- Configuration is a four-key YAML file or env vars, which is a good fit for the "simple" goal.

**Gaps**
- There are no published release binaries or images, no install script and no systemd unit file.
- Building from source needs Go 1.26.3, Task and templ generation. The `*_templ.go` files are git-ignored,
  so a plain `go build` on a fresh clone fails.
- ARM builds with CGO require a native arm64 builder or Docker buildx.
- Missing for a public-facing VPS: TLS (so a reverse proxy is needed), and the auth from requirement 3.
- README setup steps do not yet cover OIDC, since it does not exist.

---

## Cross-cutting findings

1. **No authentication or authorization.** The app is unauthenticated remote code execution on any reachable
   interface. See requirement 3.
2. **Secrets at rest.** Connection passwords are in clear text, and global settings are shown in plain text.
   Add encryption with a key from the environment, and a secret-typed setting that is not shown.
3. **No audit trail.** Jobs record no submitter, and tool, connection and hook edits are not logged.
   Hooks are a partial workaround.
4. **Documentation is stale in places.** `README.md` describes the app as a runner for `iperf3`, `ping` and
   `traceroute`. `README.docker.md` references a justfile.
5. **Large uncommitted change set.** About 30 files are modified and many new packages are untracked
   (`jsrun`, `scriptdb`, `httpx`, `storefs`, hooks, and others). The tests pass, but none of this work is in git history.
   Commit it in logical pieces before starting the OIDC work.
6. **Test coverage is good for a project this young.** Every new package has tests. The gaps are `persistence`,
   `storefs` and `cmd`, plus no end-to-end tests against real database servers or the container image.

## Recommended order of work

1. **Commit the current working tree** in logical commits. (Small)
2. **Authentication and roles with OIDC**, covering the UI and the API. Add `submitted_by` to jobs. (Large, blocker)
3. **Recurring schedules** (cron). (Medium)
4. **Clarify the request-form requirement.** Build request and approval states only if it is a workflow. (Medium, depends on 2)
5. **Container hardening**: non-root, health check, `VOLUME`, compose file. (Small)
6. **Low-resource hardening**: DuckDB memory and thread limits, a script memory cap, and a 1 GB arm64 test run. (Small to medium)
7. **Secrets**: encrypt connection passwords at rest. (Small to medium)
8. **Release packaging**: published images and binaries, a systemd unit, refreshed README. (Small)

## Overall assessment

The technical core is solid. It covers execution (shell, SQL, Lua, JS), five databases, hooks at both levels,
one-shot scheduling and a small footprint, and the tests pass. The missing pieces are multi-user OIDC, recurring schedules
and a request workflow, and these are the product-level features. OIDC comes first, because until it exists
the application should only be run on a trusted, local network.
