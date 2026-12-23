# Contributing to OkShield

Thank you for considering contributing to **OkShield**! Every bug report, test, documentation improvement, and pull request helps make OkShield faster and more reliable.

Please read [`AGENTS.md`](AGENTS.md) and [`CODE_OF_CONDUCT.md`](CODE_OF_CONDUCT.md) before opening a pull request.

---

## Prerequisites

- **Go** matching [`go.mod`](go.mod) (`go version`)
- **Git**
- Optional: a local or remote **Docker Engine** (or Podman socket) for manual live testing

---

## Architecture & Design Guardrails

Before proposing changes, keep OkShield's core constraints in mind:

- **Pure Go & zero CGO:** Every build target must compile with `CGO_ENABLED=0` and without the heavy Moby SDK.
- **Fast & non-blocking:** Keep I/O asynchronous (via `tea.Cmd` or bounded worker pools). `Update()` and `View()` must never block.
- **Zero mandatory disk writes:** OkShield operates 100% in memory.
- **Zero AI/LLM dependencies:** `/whatsup` and `-pulse` must remain fully deterministic pure-Go algorithms.
- **Bounded memory & zero goroutine leaks:** Cap buffers, pass `context.Context` as the first parameter to every I/O function, and close response bodies promptly on cancellation or exit.
- **English-only UI and docs:** Keep user-facing strings, comments, commit messages, and documentation in English.

---

## Development Workflow

1. **Fork** the repository and clone your fork.
2. **Create a branch** from `main`:
   ```bash
   git checkout -b fix/short-description
   ```
3. **Make small, atomic commits** using [Conventional Commits](https://www.conventionalcommits.org/):
   - `feat(tui): ...` — new user-facing capability
   - `fix(docker): ...` — bug fix
   - `refactor(summarizer): ...` — code restructuring without behavior change
   - `test: ...` — tests, fuzzing, or benchmarks
   - `docs: ...` — documentation only
   - `chore: ...` — build, dependencies, or repository maintenance

   Avoid giant multi-purpose commits; keep each commit minimal and independently passing all checks.

4. **Add or update tests:** Include table-driven unit tests for new logic. Add fuzz targets or benchmarks when touching hot paths or parsers.

---

## Quality Gates (Required Before PR)

Run all of the following before pushing your branch:

```bash
test -z "$(gofmt -l .)"
go vet ./...
go build ./...
go test -race ./...
```

For performance-sensitive changes, parsers, or build changes, also run:

```bash
make bench
make build-all
go test -fuzz=FuzzNormalizeLine -fuzztime=3s ./internal/summarizer
go test -fuzz=FuzzDemuxLines -fuzztime=3s ./internal/docker
```

---

## Submitting a Pull Request

1. Push your branch to your fork and open a pull request against `main`.
2. Fill out the pull request template (summary, motivation, type of change, tests run).
3. Ensure no secrets, private endpoints, compiled binaries, or temporary files are committed.
4. Keep the diff focused on a single concern so review stays fast.

If you are reporting a security vulnerability, **do not** open a public issue or PR — follow [`SECURITY.md`](SECURITY.md) instead.

---

## License

By contributing to OkShield, you agree that your contributions will be licensed under the [MIT License](LICENSE).
