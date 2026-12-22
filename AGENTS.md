# AGENTS.md — Operational & Architecture Guide for OkShield

This document defines mandatory rules for any AI agent or developer working on **OkShield**. Read it completely before writing code or running commands.

---

## 1. Overview
**OkShield** is a fast, low-latency, low-footprint pure-Go TUI (Terminal User Interface) for production Docker infrastructure inspection (containers, networks, volumes, images), real-time metrics, and deterministic log synthesis (*Drain-style clustering* and anomaly correlation via `/whatsup` and `-pulse`). It operates 100% in memory with zero mandatory disk writes, fast startup, responsive concurrency, and a small static binary (`CGO_ENABLED=0`).

---

## 2. Rule #1: Micro-Iterative Workflow & Atomic Commits
- **NEVER make giant commits.** Every feature or fix MUST be split into small, incremental, single-purpose commits.
- **Mandatory sequence for each change:**
  1. Implement a minimal sub-component (struct, interface, style, endpoint, or fix).
  2. Run the quality gates and confirm everything passes:
     - `gofmt -l .` (empty output)
     - `go vet ./...`
     - `go build ./...`
     - `go test -race ./...`
  3. Commit immediately using **Conventional Commits**:
     - `feat(tui): add keyboard-first action execution and readonly mode`
     - `fix(docker): parse PullImage NDJSON errors and enrich inspect metadata`
     - `fix(summarizer): eliminate severity false positives and add Drain clustering`
  4. Proceed to the next atomic step.

---

## 3. System Architecture
```text
+-----------------------------------------------------------------------+
|                       OkShield TUI (Bubble Tea)                       |
|  [Sidebar: Views/Host/Mem] [Browser: Filterable] [Tabs: Summary|      |
|   Metrics|Details|Logs] [Processes/Anomalies] [Actions] [Status Bar]  |
+-----------------------------------+-----------------------------------+
                                    |
                                    | tea.Msg / tea.Cmd (Async, cancellable)
                                    v
+-----------------------------------------------------------------------+
|                     Core Processing Layer (Go)                        |
|  Deterministic Summarizer (Zero-AI / Pure Go):                        |
|  - Structured JSON & plain-text normalization                         |
|  - Drain-style template clustering with wildcard merging              |
|  - State/resource anomaly correlator (ExitCodes, OOM, CPU/RAM/Throt)  |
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

---

## 4. Analysis Engine: Deterministic Summary (`/whatsup` / `-pulse`)
OkShield synthesizes container health using deterministic pure-Go algorithms:
1. **Log Normalization & Drain-style Clustering:** Supports both structured JSON logs and plain text. Replaces UUIDs, IPs (IPv4/IPv6), URLs, emails, paths, hex literals, and numbers/units with wildcards (`<IP>`, `<PORT>`, `<NUM>`, `<HEX>`, `<UUID>`, `<PATH>`, `<URL>`, `<EMAIL>`). Merges variable tokens in same-length templates into `<*>` with frequency counts and severity (`ERROR`, `WARN`, `INFO`) while avoiding false positives on benign key-value pairs (`errors=0`, `timeout=30s`).
2. **Anomaly Correlation:** Evaluates `OOMKilled`, non-zero `ExitCode`, `Restarting`, recent/excessive restarts, `unhealthy` healthcheck status, normalized CPU saturation (respecting `NanoCPUs` and `OnlineCPUs`), RAM pressure, and significant CPU throttling ratios. Cleanly exited containers (`ExitCode == 0`) are reported as stopped, not failed.

---

## 5. Performance & Resource Budget
OkShield targets **both speed/responsiveness and lightweight efficiency** — never sacrifice UX latency or concurrency for artificial limits:
1. **Fast & Non-Blocking:** Use concurrent API calls with bounded worker pools, real-time `/events` over blind polling, and decouple fast `Inspect`/`Logs` from slow 1s `Stats` snapshots. Keep hot paths allocation-conscious.
2. **Lightweight Memory:** Target `<30MB` resident memory in normal production use.
3. **Bounded Buffers:** Never accumulate unbounded slices. Cap rendered log lines at 500 per container and keep fixed-size ring buffers for metric history.
4. **Zero Mandatory Disk Writes:** Operate 100% in memory.
5. **Zero Goroutine Leaks:** Every streaming call (`/events`, `/stats`, `/logs`) and per-selection request must use cancellable `context.Context` and close response bodies promptly on view switch or exit.

---

## 6. Visual Style & UX Guidelines
- English-only UI.
- Warm Gruvbox/Superfile-inspired dark palette defined in `internal/tui/theme.go` with embedded top titles and bottom-right badges.
- Solid pill-style status badges with high contrast:
  - ` RUN ` / ` OK `: `ColorBadgeOK` (sage green) with dark text.
  - ` WARN `: `ColorBadgeWarn` (amber) with dark text.
  - ` ERR ` / ` DOWN `: `ColorBadgeErr` (coral red) with white text.
  - ` INFO `: `ColorBadgeInfo` (cyan) with dark text.
- Display OkShield's live heap usage (`runtime.MemStats.Alloc`) in the sidebar and a visible status bar at the bottom for errors, confirmations, and toasts.
- Keyboard-first operability for every view, filter, action, and confirmation modal; optional mouse support (`--no-mouse`).

---

## 7. Testing & Verification
- Every package with logic (`docker`, `summarizer`, `tui`, `version`, `cmd/okshield`) should have table-driven unit tests and pass `go test -race ./...`.
- Include fuzz tests (`FuzzNormalizeLine`, `FuzzDemuxLines`) for hostile/malformed inputs and benchmarks for hot paths (`BenchmarkNormalizeLine`, `BenchmarkClusterLogs10k`, `BenchmarkDemuxLines`).
- Verify goroutine cleanup on streaming cancellations.
- Optional live integration tests run against a local or remote Docker Engine (`DOCKER_HOST` / `DOCKER_CONTEXT`).
- Verify cross-compilation with `CGO_ENABLED=0` across `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64`.

---

## 8. Repository Structure & Code Conventions
```text
cmd/okshield/        -> main entrypoint (flags, signals, -pulse one-shot, TUI wiring)
internal/tui/        -> Bubble Tea models, lipgloss styles, overlays, actions, filters
internal/docker/     -> pure-Go Docker Engine API client (REST, streams, mTLS, SSH, contexts)
internal/summarizer/ -> normalization, JSON parsing, Drain-style clustering, anomaly correlator
internal/version/    -> build metadata (injected via -ldflags or runtime buildinfo)
```
- **Everything under `internal/`** except `cmd/`: no public Go API surface.
- **Async I/O only:** All Docker operations run in `tea.Cmd` or goroutines emitting `tea.Msg`. `Update()` and `View()` never block.
- **Context first:** Every I/O function takes `context.Context` as its first parameter.
- **Pre-commit gates:** `gofmt -l .` empty, `go vet ./...`, `go build ./...`, and `go test -race ./...` green.

---

## 9. Environment Variables & Cross-Compilation
- Never commit secrets, tokens, or private endpoints. `.env.example` (tracked) documents optional standard environment variables only: `DOCKER_HOST`, `DOCKER_TLS_VERIFY`, `DOCKER_CERT_PATH`, `DOCKER_CONTEXT`, `NO_COLOR`.
- Cross-compile cleanly with `CGO_ENABLED=0` (pure Go, no C toolchain required):
  - `make build` (current platform)
  - `make build-arm64` (`linux/arm64`)
  - `make build-all` (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`)
