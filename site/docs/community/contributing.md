# Contributing

Contributions are welcome — bug reports, features, documentation improvements, and SDK extensions.

## Branch strategy

| Branch | Purpose |
|--------|---------|
| `main` | Stable release — no direct pushes |
| `main` | Current development branch, target PRs here |

## Development setup

```bash
git clone https://github.com/benfradjselim/ruptura.git
cd ruptura/workdir

# Build
go build ./...

# Run all tests
go test -race -timeout=120s ./...

# Coverage
go test -coverprofile=coverage.out ./...
go tool cover -func=coverage.out | grep total

# The checks CI runs on every pull request
test -z "$(gofmt -l .)"
go vet ./...
```

Requires: **Go 1.26+**

## Pull request checklist

- [ ] Targets `main`
- [ ] `go build ./...` passes
- [ ] `go test -race ./...` passes with ≥ 80% coverage on changed packages
- [ ] No hardcoded credentials or secrets
- [ ] Commit messages follow `feat:` / `fix:` / `docs:` / `test:` / `ci:` convention
- [ ] Description explains *why*, not just *what*

## Test coverage requirement

CI measures the coverage of every package and sends it to Codecov. There is no threshold that fails the build: new code comes with its tests.

```bash
# Check coverage for one package
go test -coverprofile=coverage.out ./internal/failuremodes/...
go tool cover -func=coverage.out
```

## Reporting bugs

Open an issue on GitHub with:

1. Ruptura version (`ruptura --version`)
2. `ruptura.yaml` (sanitised — remove secrets)
3. Relevant logs
4. Steps to reproduce

## Proposing features

Open a GitHub Discussion under the *Ideas* category. Include:

- Problem statement
- Proposed solution
- Alternatives considered

Large features (new input source, new failure mode, new output) benefit from a short design doc before implementation.

## Code style

- **Go 1.26**, the version in `go.mod`
- Immutable data patterns — never mutate a struct in-place, return new copies
- No comments explaining *what* the code does — only *why* (non-obvious constraints)
- Files ≤ 800 lines, functions ≤ 50 lines
- Module path: `github.com/benfradjselim/ruptura`
