# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- Pure-Go Docker Engine API client supporting `unix://`, `npipe://`, `tcp://`, `https://` with mTLS (`DOCKER_TLS_VERIFY`, `DOCKER_CERT_PATH`), `ssh://` (`docker system dial-stdio`), Docker CLI contexts (`DOCKER_CONTEXT` / `~/.docker/config.json`), and automatic socket discovery (Rootless Docker, Docker Desktop, OrbStack, Colima, Podman).
- Real-time `/events` subscription, live `StreamStats`, and follow-mode `StreamLogs` with prompt cancellation via `context.AfterFunc`.
- Docker Compose metadata (`[project]` labels in browser and `compose` row in Details), `ImageID` tracking, `ContainerTop`, `DiskUsage` (`/system/df`), `KillContainer`, `PruneImages`, and `PruneVolumes`.
- Interactive multi-pane Bubble Tea TUI with `Containers`, `Networks`, `Volumes`, and `Images` views, four inspector tabs (`Summary`, `Metrics`, `Details`, `Logs`), Unicode Braille charts/sparklines, visible status bar, mouse support (`bubblezone`), and clipboard copy (system clipboard + tmux/screen-aware OSC 52).
- Keyboard-first actions and confirmations (`Tab`, `←`/`→`, `Enter`, `y`/`n`/`Esc`), direct shortcuts (`r`, `s`, `p`, `x`, `d`, `y`, `f`, `e`, `F`, `t`), multi-container `DisconnectNetwork` picker, and `-readonly` audit mode with `[RO]` indicator.
- Interactive substring filtering (`f` and `/filter <text>`) across resource lists and logs, plus log severity cycling (`ALL` → `ERROR` → `WARN` → `INFO`).
- Production CLI flags (`-pulse`, `-format text|json`, `-container`, `-unhealthy-only`, `-docker-host`, `-context`, `-readonly`, `-no-mouse`, `-no-color`/`NO_COLOR`, `-interval`, `-timeout`, `-tail`, `-cpu-threshold`, `-mem-threshold`), `SIGINT`/`SIGTERM` handling via `signal.NotifyContext`, and semantic `-pulse` exit codes (`0` healthy/stopped, `1` degraded, `2` failed/error).
- Deterministic structured JSON and plain-text log normalization, expanded timestamp stripping (ISO-8601/RFC3339, Go, syslog, Nginx/Apache, Redis), IPv6/URL/email wildcards, Drain-style template merging (`<*>`), and configurable anomaly correlation.
- Unit tests (`cmd/okshield`, `docker`, `summarizer`, `tui`, `version`), fuzz targets (`FuzzNormalizeLine`, `FuzzDemuxLines`), goroutine-leak regression tests, and hot-path benchmarks.
- Comprehensive `README.md`, `MIT` `LICENSE`, `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, and cross-platform build tooling (`Makefile`, `build.ps1`).

### Changed
- Refocused architecture and `AGENTS.md` on fast, low-latency, low-footprint pure-Go operation with bounded concurrent worker pools and zero mandatory disk writes.
- Parallelized resource snapshots, decoupled fast `Inspect`/`Logs`/`Top` from 1s `Stats`, and adopted an 8-worker pool for `/whatsup` and `-pulse`.
- Replaced `clear(m.history)` with dead-container / oldest-entry eviction and relaxed periodic refresh to 10s when `/events` is active.
- Optimized `NormalizeLine` hot path (12 → 3 allocs/op, zero-alloc severity detection and strict IPv4 validation) and made `wrapBody` style creation lazy.
- Updated `Makefile` with `test-race`, `bench`, and `build-all` targets and removed hardcoded `git.exe` path in `build.ps1`.
- Switched UI strings to English-only and universal standard Unicode glyphs.

### Fixed
- Eliminated cumulative `scheduleRefresh()` polling loop duplication after Docker actions.
- Fixed oversized (`>256 KiB`) multiplexed log frame desynchronization, honored `Content-Type` (`raw-stream` vs `multiplexed-stream`), and capped `bufPool` retention.
- Parsed NDJSON errors returned inside HTTP `200 OK` bodies on `PullImage`, extended per-action timeouts (`25s` stop/restart, `5m` pull), and ensured `RemoveContainer` explicitly warns before force-removing active containers.
- Decoupled pooled `ssh://` `dial-stdio` process lifetime from individual dial contexts.
- Fixed severity false positives (`errors=0`, `timeout=30s`, `/api/errors`, `no error`), cleanly stopped container classification (`ExitCode == 0` → `Stopped`), multi-core/`NanoCPUs` CPU scaling, and stale restart/throttling alerts.
- Fixed stdout race on OSC 52 writes, surfaced clipboard errors honestly, prevented duplicate `bubblezone` initialization, synced `visibleClusters`, matched `imageDetails` by `ImageID`/`:latest`, corrected `Processes` footer denominator, and made `truncate`/help modal responsive to narrow/short terminals.

### Security
- Added `SanitizeLine` to strip ANSI CSI/OSC/control characters from logs, healthcheck outputs, `top` rows, and env values before rendering.
- Redacted sensitive environment variables and credentialed connection URIs as `KEY=***` in container details.
- Added best-effort `X-Registry-Auth` support from `~/.docker/config.json` on `PullImage`, plus `mTLS` verification and `16 MiB` JSON response capping.

[Unreleased]: https://github.com/CarlosArguelloDev/okshield/commits/main
