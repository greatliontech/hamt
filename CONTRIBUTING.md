# Contributing to `hamt`

Thank you for considering contributing to `hamt`.

## Prerequisites

- Go `1.26.4` or newer (`hamt` is pure Go and builds/tests with `CGO_ENABLED=0`; running `go test -race` requires `CGO_ENABLED=1` and a C compiler)

## Running Checks Locally

```sh
# Format check
gofmt -l .

# Vet
go vet ./...

# Unit, property, and example tests
go test -count=1 ./...

# Race detector (requires CGO_ENABLED=1 and a C compiler)
go test -race -count=1 ./...

# Fuzz smoke check
go test -run=^$ -fuzz=FuzzMapAndBuilderOps -fuzztime=10s .
```

If you use [Task](https://taskfile.dev/), `task check` runs `go vet ./...` and `go test -race ./...`.

## Behavioral Contract

The package contract and invariants are documented in [`docs/spec.md`](docs/spec.md).

## Pull Requests

- Keep changes focused and well-tested. Bug fixes should include a regression test that fails before the fix.
- Follow [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `perf:`, `docs:`, `refactor:`, `test:`, `chore:`) so automated releases stay accurate.
- Keep `go.mod` and `go.sum` tidy (`go mod tidy`) and avoid introducing runtime dependencies beyond the Go standard library.
