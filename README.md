# Job Runner

Job Runner is a small web application that runs predefined command-line tools
(iperf3, ping, traceroute, ...) on the host and streams their output live to
your browser. Tools are described in simple YAML files, so adding a new one
requires no code changes.

- **Backend:** Go + [Fiber](https://gofiber.io), WebSocket streaming of command output
- **Frontend:** Vue 3 + Vite (embedded into the Go binary at build time)
- **Task runner:** [Task](https://taskfile.dev)
- **Default port:** `8089`

## Requirements

| Purpose | Needs |
|---|---|
| Build / develop | Go 1.24+, Node.js 20+, [Task](https://taskfile.dev/installation/) |
| Live reload (optional) | [air](https://github.com/air-verse/air) |
| Run the bundled tools | `iperf3`, `ping`, `traceroute` on the host's `PATH` |
| Containers (optional) | Docker with buildx |

## Quick start

```sh
task dev
```

This runs the Go backend (with `air` if installed, otherwise `go run .`) and the
Vite dev server together, on whatever OS you are on. It installs web
dependencies and builds `web/dist` on first run if needed.

- Backend / API: http://localhost:8089
- Vite UI with hot reload: http://localhost:5173 (proxies `/api` to the backend)

## Tasks

Run `task --list` for the full list.

| Task | Description |
|---|---|
| `task dev` | Run backend and web UI in dev mode on the current OS |
| `task dev-api` / `task dev-web` | Run only the backend or only the Vite server |
| `task build-all` | Build binaries for linux/amd64, linux/arm64 and darwin/arm64 into `deploy/` |
| `task build-amd64-linux`, `build-arm-linux`, `build-arm-macos` | Build a single target |
| `task package` | Build everything and lay out `deploy/<os>/<arch>/` with the binary and `tools/` |
| `task clean` | Remove `deploy/` |
| `task docker-build` | Build the Docker image |
| `task docker-build-multi` | Build a multi-arch image (amd64 + arm64) locally |
| `task docker-build-push TAG=registry/user/jobrunr:latest` | Build and push a multi-arch image |

See [README.docker.md](README.docker.md) for Docker details.

## Running a build

The binary serves the embedded UI and API and expects a `tools/` directory next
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
- `command`: command line template; `{{.name}}` is replaced by the parameter value
- `tool_parameters`: inputs rendered as form fields (`param_name` is the template
  variable, `param_label` is the field label)

Only run Job Runner where you trust its users: it executes the configured
commands on the host with the privileges of the server process.

## API

| Endpoint | Description |
|---|---|
| `GET /api/available_tools` | List of configured tools |
| `GET /api/selected_tool/:tool` | Definition for one tool |
| `GET /api/ws` | WebSocket: run a tool and stream its output |
| `GET /api/ws_text` | WebSocket: line-oriented variant |

## Project layout

```
main.go                     Fiber server, embeds web/dist
app/backend/                Routes, tool manager, WebSocket handlers
app/persistence/            Persistence helpers
app/utility/                Shared helpers
tools/                      Tool definitions (YAML)
web/                        Vue 3 + Vite frontend
Taskfile.yml                Build, dev and Docker tasks
Dockerfile                  Multi-stage, multi-arch image
```
