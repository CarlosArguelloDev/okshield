# ✦ OkShield

A fast, lightweight, pure-Go terminal UI (TUI) and deterministic health/log synthesis engine for production Docker infrastructure.

OkShield runs **100% in memory** with **zero mandatory disk writes**, **zero CGO**, and **zero AI/LLM dependencies**. It compiles to a single static ~8 MB binary and talks directly to the Docker Engine API without pulling in the heavy Moby SDK.

---

## Why OkShield?

- **Fast & non-blocking:** Bounded concurrent worker pools for resource snapshots and `/whatsup` scans, real-time `/events` subscription instead of blind polling, and fast `Inspect`/`Logs`/`Top` decoupled from slow 1-second `Stats` calls.
- **Lightweight footprint:** Pure-Go binary (~7.9–8.9 MB stripped), bounded in-memory buffers (500 log lines/container, 120-sample metrics ring buffer), live self-heap indicator in the sidebar, and prompt stream cancellation via `context.Context`.
- **Deterministic log intelligence (No AI):** Parses both structured JSON and plain-text logs, strips volatile timestamps, normalizes dynamic tokens (`<IP>`, `<PORT>`, `<UUID>`, `<HEX>`, `<PATH>`, `<URL>`, `<EMAIL>`, `<NUM>`), merges variable parameters with Drain-style clustering (`<*>`), and correlates log severity with container state and resource pressure.
- **Production-ready connectivity:** Connects over `unix://`, `npipe://`, `tcp://`, `https://` with mTLS, `ssh://` (`docker system dial-stdio`), and Docker CLI contexts (`DOCKER_CONTEXT` / `~/.docker/config.json`), with automatic Unix socket discovery for Rootless Docker, Docker Desktop, OrbStack, Colima, and Podman.
- **Safe & keyboard-first:** Every view, filter, action, and confirmation prompt is operable from the keyboard, with optional mouse support (`-no-mouse`), a `[RO]` read-only mode (`-readonly`), explicit confirmations for destructive actions, and a multi-container picker before disconnecting networks.

---

## Features

- **Multi-resource TUI:** Inspect **Containers** (with Docker Compose `[project]` labels), **Networks**, **Volumes**, and **Images** (including `Used by` matching via `ImageID` and implicit `:latest`).
- **Four Inspector Tabs:**
  - **Summary (`/whatsup`):** Prioritized health pulse showing running, degraded, failed, and cleanly stopped containers with top deduplicated log templates and correlated anomalies.
  - **Metrics:** Real-time Unicode Braille charts and sparklines for CPU %, Memory %, Network RX/TX throughput, and Disk I/O, scaled dynamically to `NanoCPUs` / `OnlineCPUs`.
  - **Details:** Ports, networks, mounts, Compose project/service, entrypoint, working directory, user, logging driver, last 3 healthcheck log outputs, running processes (`top`), redacted environment variables, and labels.
  - **Logs:** Multiplexed/raw stream demuxing with ANSI/OSC sanitization, Drain-style template summary, live follow mode (`F`), timestamps toggle (`t`), severity cycling (`e`), substring filtering (`f`), unsupported log-driver notices (`none`, `awslogs`, `gcplogs`), and clipboard copy (system clipboard + tmux/screen-aware OSC 52).
- **Scriptable CLI (`-pulse`):** One-shot health reports in `text` or `json` format with container filtering, `-unhealthy-only`, configurable thresholds, and semantic exit codes (`0`, `1`, `2`) for cron, CI, or incident scripts.

---

## Layout Preview

```text
┌──────────────────────┬─────────────────────────────┬────────────────────────────────────────┐
│   ✦ OkShield         │ 🐳 /docker/containers       │ ▸ Summary │ Metrics │ Details │ Logs   │
│                      ├─────────────────────────────┼────────────────────────────────────────┤
│ > 🐳 Containers      │ >  RUN  [shop] api          │ Deterministic Pulse (/whatsup)         │
│   ⇄  Networks        │    RUN  [shop] web          │  RUN  2    WARN  1    DOWN  0          │
│   ▣  Volumes         │    WARN worker              │                                        │
│   ◈  Images          │    DOWN migrate             │  WARN  worker  CPU 92.4% · RAM 61.0%   │
│                      │                             │   ERR  x48: dial <IP>:<PORT> refused   │
│ ▪ Host ───────────── │                             │   WARN x12: Failed login for <*>       │
│   host prod-01       │                             │                                        │
│   dkr   OK           │                             │                                        │
│   mem  4.8MB         │                             │                                        │
│                      │                             │                                        │
│ ↑/↓ Scroll  1-4 View │                             │                                        │
│ ←/→ Tabs    tab Foc  │                             │                                        │
│ ? Whatsup   / Cmd    │                             │                                        │
│ q Quit               └───────────────┤Browser├┤2/4─┴────────────────────────┤Summary├┤1/4─┘
┌─┤Processes├────────────────────────────────────────┬─┤Actions · worker├─────────────────────┐
│  RUN  2 ok   WARN  1 warn   DOWN  0 err            │ [ ↻ Restart ]  [ ■ Stop ]  [ ‖ Pause ] │
│  ERR  worker: CPU spike: 92.4% (92% of cap)        │ [ ✕ Kill ]  [ >_ Shell ]  [ ✕ Rm ]     │
└────────────────────────────────────┤1/4 unhealthy├─┴─────────────────────────┤Actions├┤6├──┘
 /whatsup ready · 2 ok · 1 warn · 0 err · 1 stop             ? pulse · / cmd · f filter · q quit
```

---

## Installation

### Via `go install`

Requires **Go 1.26.4+** (as declared in [`go.mod`](go.mod)):

```bash
go install github.com/CarlosArguelloDev/okshield/cmd/okshield@latest
```

### Build from source

```bash
git clone https://github.com/CarlosArguelloDev/okshield.git
cd okshield
make build       # outputs bin/okshield (CGO_ENABLED=0, stripped)
make build-all   # linux/amd64, linux/arm64, darwin/arm64, windows/amd64
```

On Windows (PowerShell):

```powershell
.\build.ps1 -Target local   # or: arm64, all
```

---

## Quick Start

### Interactive TUI

```bash
# Connect to the active Docker context or auto-detected Unix socket / named pipe
okshield

# Production audit mode (disables all mutating actions, shows [RO] badge)
okshield -readonly

# Inspect a remote server over SSH (no exposed Docker TCP port required)
okshield -docker-host ssh://ops@prod.example.com

# Inspect using a named Docker CLI context
okshield -context prod

# Disable mouse capture for native terminal text selection
okshield -no-mouse
```

### One-Shot Health Report (`-pulse`)

```bash
# Human-readable report for all containers
okshield -pulse

# JSON report showing only degraded or failed containers
okshield -pulse -format json -unhealthy-only

# Filter by container name substring with custom thresholds
okshield -pulse -container api -cpu-threshold 80 -mem-threshold 85 -tail 300 -timeout 30s
```

Sample `-pulse` text output:

```text
=== OKSHIELD /WHATSUP (4 total: 2 running, 1 degraded, 0 failed, 1 stopped) ===
- worker [running] healthy=false anomalies=[CPU spike: 92.4% (92% of cap)]
    [ERROR] x48: Connection refused to <IP>:<PORT>
    [WARN] x12: Failed login for <*>
- api [running] healthy=true anomalies=[]
    [INFO] x140: http request ok status=<NUM>
```

#### `-pulse` Exit Codes

| Code | Meaning |
|---:|---|
| `0` | All containers are healthy or cleanly stopped (`ExitCode == 0`). |
| `1` | One or more containers are degraded (anomalies or `ERROR` logs), none failed. |
| `2` | One or more containers failed (non-zero `ExitCode`, `OOMKilled`, `Dead`), or a CLI/connection error occurred. |

---

## CLI Flags

| Flag | Default | Description |
|---|---|---|
| `-version` | `false` | Print build information and exit. |
| `-pulse` | `false` | Run deterministic `/whatsup` report once and exit. |
| `-format` | `text` | Output format for `-pulse` (`text` or `json`). |
| `-container` | `""` | Substring filter on container name for `-pulse`. |
| `-unhealthy-only` | `false` | Include only degraded or failed containers in `-pulse`. |
| `-docker-host` | `$DOCKER_HOST` | Docker endpoint (`unix://`, `tcp://`, `https://`, `ssh://`, `npipe://`). |
| `-context` | `$DOCKER_CONTEXT` | Docker CLI context name. |
| `-readonly` | `false` | Disable mutating Docker actions in the TUI. |
| `-no-mouse` | `false` | Disable mouse capture (enables native terminal selection). |
| `-no-color` | `false` | Disable ANSI colors (also respects `NO_COLOR`). |
| `-interval` | `1s` | Live metrics polling interval. |
| `-timeout` | `20s` | Timeout for `-pulse` and `/whatsup` scans. |
| `-tail` | `200` | Number of log lines analyzed per container in `-pulse`. |
| `-cpu-threshold` | `85.0` | Normalized CPU % anomaly threshold. |
| `-mem-threshold` | `85.0` | RAM % anomaly threshold. |

### Environment Variables

| Variable | Purpose |
|---|---|
| `DOCKER_HOST` | Default Docker Engine endpoint. |
| `DOCKER_CONTEXT` | Docker CLI context override (reads `~/.docker/config.json` and `contexts/meta/`). |
| `DOCKER_TLS_VERIFY` | Enable TLS verification for `tcp://` endpoints when set to a non-zero value. |
| `DOCKER_CERT_PATH` | Directory containing `ca.pem`, `cert.pem`, and `key.pem` for mTLS. |
| `NO_COLOR` | Disable ANSI colors when set to any non-empty value. |

When no host or context is explicitly configured, OkShield probes sockets in this order on Unix: active `currentContext` → `$XDG_RUNTIME_DIR/docker.sock` (Rootless Docker) → `~/.docker/run/docker.sock` (Docker Desktop) → `~/.orbstack/run/docker.sock` (OrbStack) → `~/.colima/default/docker.sock` (Colima) → `/var/run/docker.sock` → `$XDG_RUNTIME_DIR/podman/podman.sock` → `/run/podman/podman.sock`.

---

## Keybindings & Slash Commands

### Navigation & Global

| Key | Action |
|---|---|
| `1`–`4` | Switch view (`Containers`, `Networks`, `Volumes`, `Images`). |
| `Tab` / `Shift+Tab` | Cycle focus across panes (`Sidebar`, `Inspector`, `Processes`, `Actions`). |
| `↑`/`k`, `↓`/`j` | Navigate resource list or scroll the focused pane. |
| `←`/`h`, `→`/`l` | Switch inspector tabs (or cycle buttons when `Actions` is focused). |
| `Enter` | Focus the main inspector pane (or run the highlighted button in `Actions`). |
| `f` | Open interactive substring filter (`Enter` apply, `Esc` clear). |
| `?` | Run deterministic `/whatsup` synthesis. |
| `/` or `:` | Open command bar and help overlay (`Tab` autocompletes). |
| `y` | Copy primary identifier of selected resource (or deduplicated logs on `Logs` tab). |
| `q` / `Ctrl+C` | Cancel active streams/requests and quit. |

### Container & Resource Actions

| Key | Action |
|---|---|
| `r` | Restart running container (25s timeout). |
| `s` | Stop running/paused container (25s timeout) or start stopped container. |
| `p` | Pause running container or unpause paused container. |
| `x` | Open interactive shell via `docker exec -it` (honors `-docker-host` / `-context`). |
| `d` | Prompt removal of selected container (warns explicitly before force-removing active containers). |
| `y` / `Enter` | Confirm pending destructive action. |
| `n` / `Esc` | Cancel pending destructive action. |
| `←`/`→` (in confirm) | Choose target container when disconnecting from a network with multiple containers. |

### Tab-Specific Shortcuts

| Tab | Key | Action |
|---|---|---|
| `Metrics` | `m` / `Space` (or `↑`/`↓` focused) | Switch plotted metric (`CPU %`, `Memory %`, `Net RX/TX`, `Disk I/O`). |
| `Logs` | `F` | Toggle live follow log stream (`follow=1`). |
| `Logs` | `t` | Toggle log timestamps (for follow mode). |
| `Logs` | `e` | Cycle severity filter (`ALL` → `ERROR` → `WARN` → `INFO`). |

### Slash Commands

| Command | Aliases | Key | Description |
|---|---|---|---|
| `/whatsup` | `/pulse` | `?` | Run deterministic container health summary. |
| `/containers` | `/c` | `1` | Switch to Containers view. |
| `/networks` | `/n` | `2` | Switch to Networks view. |
| `/volumes` | `/v` | `3` | Switch to Volumes view. |
| `/images` | `/img` | `4` | Switch to Images view. |
| `/filter <text>` | `/find` | `f` | Filter resource lists and logs (empty clears). |
| `/help` | `/h` | — | Show the help overlay. |
| `/quit` | `/q`, `/exit` | `Ctrl+C` | Exit OkShield. |

---

## Architecture

```text
+-----------------------------------------------------------------------+
|                       OkShield TUI (Bubble Tea)                       |
|  [Sidebar: Views/Host/Mem] [Browser: Filterable] [Tabs: Summary|      |
|   Metrics|Details|Logs] [Processes/Anomalies] [Actions] [Status Bar]  |
+-----------------------------------+-----------------------------------+
                                    | tea.Msg / tea.Cmd (async, cancellable)
                                    v
+-----------------------------------------------------------------------+
|                     Core Processing Layer (Go)                        |
|  Deterministic Summarizer (zero AI / pure Go):                        |
|  - Structured JSON & plain-text normalization                         |
|  - Drain-style template clustering with <*> wildcard merging          |
|  - State/resource anomaly correlator (ExitCode, OOM, CPU/RAM/Throt)   |
+-----------------------------------+-----------------------------------+
                                    |
                                    v
+-----------------------------------------------------------------------+
|                     Docker Engine API Client (Go)                     |
|  - Transports: unix://, npipe://, tcp:// (+mTLS), ssh://, contexts    |
|  - Bounded concurrent worker pools for /whatsup & resource snapshots  |
|  - Real-time /events stream, live stats stream, follow log stream     |
|  - Pure Go, zero CGO, zero mandatory disk writes                      |
+-----------------------------------------------------------------------+
```

```text
cmd/okshield/        CLI flags, signal handling, concurrent -pulse, TUI wiring
internal/tui/        Bubble Tea models, styles, filters, actions, overlays
internal/docker/     Pure-Go Docker Engine REST/stream client (mTLS, SSH, contexts)
internal/summarizer/ Normalization, JSON parsing, Drain-style clustering, correlator
internal/version/    Build metadata (-ldflags + runtime/debug buildinfo fallback)
```

---

## Benchmarks & Binary Sizes

Measured on `linux/amd64` (Intel Xeon @ 2.30 GHz, Go 1.26.4):

| Benchmark | Speed | Allocations |
|---|---:|---:|
| `BenchmarkNormalizeLine` | `1,253 ns/op` | `112 B/op · 3 allocs/op` |
| `BenchmarkNormalizeLineJSON` | `5,155 ns/op` | `1,056 B/op · 31 allocs/op` |
| `BenchmarkClusterLogs10k` | `20.7 ms/op` | `2.97 MB/op` |
| `BenchmarkDemuxLines` | `55.5 µs/op` | `57.5 KB/op · 17 allocs/op` |
| `BenchmarkBrailleSparkline` | `463 ns/op` | `80 B/op · 1 alloc/op` |

Stripped static binary sizes (`CGO_ENABLED=0 -ldflags "-s -w"`):

| Target | Size |
|---|---:|
| `linux/arm64` | `7.9 MB` |
| `darwin/arm64` | `8.1 MB` |
| `linux/amd64` | `8.5 MB` |
| `windows/amd64` | `8.9 MB` |

---

## Security Posture

- **Environment variable redaction:** Sensitive keys (`PASS`, `SECRET`, `TOKEN`, `KEY`, `CREDENTIAL`, `AUTH`, `PRIVATE`, `DSN`, `COOKIE`, `JWT`, `BEARER`, `SALT`, `CONNECTION`) and URLs with embedded credentials (`user:pass@host`) are masked as `KEY=***` in container details.
- **Terminal safety:** Container logs, healthcheck outputs, `top` cells, and environment values are stripped of ANSI CSI/OSC/control sequences before rendering.
- **Read-only operations:** `-readonly` removes mutating actions from the UI and rejects mutating shortcuts.
- **Safe registry pulls:** `PullImage` sends best-effort `X-Registry-Auth` credentials from `~/.docker/config.json` and parses NDJSON response errors reported inside `200 OK` streams.
- **Encrypted remote transports:** Prefer `ssh://` or `https://` with mTLS (`DOCKER_TLS_VERIFY=1` + `DOCKER_CERT_PATH`) over unencrypted `tcp://:2375`.

---

## Development

```bash
gofmt -l .                 # must output nothing
go vet ./...
go build ./...
make test-race             # go test -race -count=1 ./...
make bench                 # go test -bench=. -benchmem -count=1 ./...

# Fuzz smoke tests
go test -fuzz=FuzzNormalizeLine -fuzztime=3s ./internal/summarizer
go test -fuzz=FuzzDemuxLines -fuzztime=3s ./internal/docker
```

See [`AGENTS.md`](AGENTS.md) for architecture conventions and the atomic commit workflow.

---

## Project Status & License

OkShield is currently in pre-`v0.1.0` active development; automated CI workflows and tagged releases are still being set up.

- **License:** [MIT License](LICENSE)
- **Contributing:** [CONTRIBUTING.md](CONTRIBUTING.md)
- **Security:** [SECURITY.md](SECURITY.md)
- **Code of Conduct:** [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)
- **Changelog:** [CHANGELOG.md](CHANGELOG.md)
