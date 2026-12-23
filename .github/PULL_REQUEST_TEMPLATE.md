## Summary

<!-- Describe what this PR changes in 1-3 sentences. -->

## Motivation / Context

<!-- Link related issue(s) or explain why this change is needed. -->

## Type of Change

- [ ] Bug fix (`fix`)
- [ ] New feature (`feat`)
- [ ] Refactor (`refactor`)
- [ ] Tests / fuzzing / benchmarks (`test`)
- [ ] Documentation (`docs`)
- [ ] Chore / build / maintenance (`chore`)

## Testing Performed

<!-- List commands run (including any live Docker checks or benchmarks). -->

```bash
# Example:
go test -race -count=1 ./...
```

## Pre-merge Checklist

- [ ] Commits are small, atomic, and follow [Conventional Commits](https://www.conventionalcommits.org/)
- [ ] `gofmt -l .` produces empty output
- [ ] `go vet ./...` passes
- [ ] `go build ./...` passes (`CGO_ENABLED=0`)
- [ ] `go test -race ./...` passes
- [ ] No secrets, tokens, private endpoints, or build artifacts are included
- [ ] Documentation / `README.md` / `CHANGELOG.md` updated if user-facing behavior changed
