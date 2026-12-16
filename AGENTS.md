# depflow

Go CLI that finds open Dependabot pull requests, plans a deterministic order, and merges them one at a time. All GitHub access goes through the `gh` CLI as a subprocess. Flags and behavior: `docs/README.md`.

## Architecture

`cmd` wires each run: `discovery` finds and classifies the PRs (by the rules in `dependabot`), `selection` filters, orders (`planner`) and limits them, and `executor` merges them. `go doc ./internal/<package>` describes each package.

- Interfaces live with their consumer: `discovery.Source`, `executor.Operator`, `executor.Progress`.
- `dependabot` stays independent of `githubcli`; `discovery` maps the one's types to the other's.
- User input is parsed once, by `repo.Parse` and `merge.ParseMethod`; everything past that takes a `repo.Repository` or a `merge.Method`.
- A command settles its repository once and passes it to every later `gh` call.

## Conventions

- Pass every string that came from GitHub through `terminal.Sanitize` before printing it.
- A status line's marker and its color are declared once, in the table in `internal/status/status.go`, and printed with that declaration, as in `deps.printStatus(w, status.Merged, ...)`, which sanitizes its text before it adds the color.
- Tests in `cmd`, `discovery` and `executor` use the in-memory `githubtest.GitHub`: describe its state, timed changes included, and assert on the calls it records. Run anything that waits inside `synctest.Test`, where time is virtual, and assert exact durations. In `githubcli`, `stubExecutor` stands in for `gh`.
- `README.md` is a landing page for people who have never heard of depflow, so keep it short. Document flags and behavior in the `docs/` page for the task. The release archives ship `docs/*.md`, so write them for users.
- When `plan` or `execute` output changes, remake the README's recording with `uv run docs/demo/record.py` (about six minutes, no GitHub access).
- The README's install command builds the archive name from `uname`, so it must match the name template in `.goreleaser.yaml`.
- `cz bump` owns the version and `CHANGELOG.md`. CI fails a PR whose commits call for a release (`feat`, `fix`, `refactor`, `perf`, breaking) without a bump, or that has a bump when none do.
- `pre-commit run --all-files` covers the lint, tidy, test and coverage checks CI requires.

## Agent skills

### Issue tracker

GitHub Issues on JakeTRogers/depflow, through `gh`. See `docs/agents/issue-tracker.md`.

### Triage labels

The five default labels, each named after its role. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context. Read `GLOSSARY.md` before naming a concept in code, docs or output, and any ADR in `docs/adr/` on the area you're changing. See `docs/agents/domain.md`.
