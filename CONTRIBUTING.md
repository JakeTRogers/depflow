# Contributing

You need Go 1.27 or later. The devcontainer has that and every other tool mentioned here.

## Build and test

```bash
go build -o depflow .    # Build the binary
go test ./... -v         # Run the tests
go vet ./...             # Look for suspicious code
scripts/test-coverage.sh # Run the tests with the race detector and check the coverage
```

## Before you commit

The project uses [pre-commit](https://pre-commit.com). Run `pre-commit install` once, and every commit is checked:

- The **tests** pass with the race detector on.
- **Coverage** across all packages meets the minimum set in `scripts/test-coverage.sh`.
- **golangci-lint** has no complaints, and the code is formatted with `gofmt`.
- **go.mod** and **go.sum** are tidy (`go mod tidy` changes nothing).
- The **commit message** follows [Conventional Commits](https://www.conventionalcommits.org) (checked by Commitizen).
- Files are tidy: valid JSON and YAML, no trailing whitespace, nothing too large.

To check everything without committing, run `pre-commit run --all-files`.

## Find your way around

- [AGENTS.md](AGENTS.md) explains the architecture, the conventions and the pitfalls. It is written for coding agents, but works just as well for people.
- [GLOSSARY.md](GLOSSARY.md) defines the words that the code and the documentation use.

## Documentation

The [README](README.md) introduces depflow to people who have never heard of it, so keep it short. Describe flags and behavior in [docs/](docs/README.md).

The recording in the README is made by a script. Run it again when the output of `plan` or `execute` changes:

```bash
uv run docs/demo/record.py
```

It runs the real depflow against made-up PRs. That takes about six minutes, needs no GitHub login, and merges nothing.
