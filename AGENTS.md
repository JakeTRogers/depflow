# depflow

Go CLI that discovers open Dependabot pull requests, plans a deterministic processing order, and executes the plan (rebase → CI wait → approve → merge → post-merge CI wait) with live progress. All GitHub access goes through the `gh` CLI as a subprocess. Full command/flag reference: `docs/` (index: `docs/README.md`).

## Commands

- Build: `go build -o depflow .`
- Test: `go test ./... -v` (single test: `go test ./cmd -run TestName -v`; race: `go test ./... -race`)
- Coverage: `scripts/test-coverage.sh` — runs the tests with `-race` and fails below the coverage minimum it sets (pre-commit and CI gate). Per function afterwards: `go tool cover -func=coverage.out`
- Static analysis: `go vet ./...`
- Full validation: `pre-commit run --all-files` (golangci-lint with `gofmt`, `go mod tidy -diff`, `go test -race`, coverage gate, file hygiene)

## Architecture

- `main.go` → `cmd/` — Cobra wiring: `root.go` (global flags, dependency injection via `commandDeps`, signal-aware `ExecuteContext`), `scan.go`, `plan.go`, `execute.go`, `version.go`, plus `discovery.go` (calls `discovery.Discover` for all three commands and applies their policies: the `--repo` rerun hint, `--security-only` failing without alerts), `merge.go` (resolves the merge method, runs `executor.Preflight` and prints what it found) and `output.go` (rendering).
- `internal/discovery/` — `Discover` lists open PRs through its `Source` port, keeps Dependabot's, reads their first commit messages (one batched GraphQL query per 100 PRs) and the open Dependabot alerts, and returns them fully classified in PR-number order, with the repository it found them in. A failed list or cancellation is fatal; a failed first-commit or alert read leaves the dependency type or security status unknown, and `Result.AlertsErr` says why. It maps `githubcli` types to `dependabot.RawPR` at the edge.
- `internal/dependabot/` — normalizes `RawPR`s and classifies them (ecosystem, change kind, release impact from the title's commit type, grouping, dependency type, dev-tooling, security status), with no dependency on `internal/githubcli`; the dependency type comes from the `updated-dependencies` YAML block in the PR's first commit message; shared `--change-kind`/ecosystem/dependency/label filters live in `filter.go`. Grouped PRs count as `major` when the update list in the PR body (not its release notes) contains a major bump.
- `internal/planner/` — deterministic ordering: release impact (non-releasing → unknown → releasing), then bucket ci → developer-tooling → patch → minor → grouped → unknown → major, with defined tie-breaking.
- `internal/selection/` — `Select` composes `dependabot.Filter`, `planner.Build` and `--limit` (processing order for plan/execute, PR-number order for scan) into one `Result`: the plan plus the Excluded, Deferred and Skipped PRs every command renders. PRs held back only by default filters (`--change-kind`, drafts) and Deferred PRs become skip lines; `Criteria.Explicit` records which default filters the user typed, which `cmd/selection.go` reads from the flags once per command.
- `internal/planfile/` — renders/parses `git rebase -i`-style plan files (`pick`/`skip` lines) for `plan -o`, `execute --edit`, `execute --plan`; `Resolve` matches picks against freshly discovered Dependabot PRs so a file can never merge anything else, and blocks picks that drifted to major; `cmd/planfile.go` renders its notices.
- `internal/executor/` — `Preflight` is the merge preflight: before any PR is modified, it reads the repository's merge capabilities, requires the merge method and checks every planned PR's merge policy, applies the `--dry-run` rule (a failed lookup becomes a warning; a disabled method, a merge queue or cancellation stays fatal), and returns the capabilities, the warnings and one blocking error, printing nothing. `Run` is the sequential stop-on-first-failure processing loop; it repeats the policy check as two merge guards per PR, before any Dependabot rebase and just before approval. Polling helpers in `wait.go`; sentinel errors in `errors.go`.
- `internal/githubcli/` — thin `gh` subprocess wrapper (list/view/approve/merge/comment/reactions/compare/runs); sets `GH_PAGER=""` and resolves the `gh` binary once.
- `internal/repo/` — `Repository` value type (host, owner, name) and the only `[HOST/]OWNER/REPO` parser; the caller supplies the default host for a bare form (`cmd/repository.go`: `GH_HOST`, else github.com). Each command settles its `Repository` once and passes it to every later `gh` call, which gets an explicit `--repo`/`--hostname`: `--repo` when given, else the repository the discovered PRs' URLs name (`discovery.Result.Repository`), else `gh repo view` (which `execute --plan` asks up front). Only the PR list of a run without `--repo` leaves `gh` to infer the repository.
- `internal/merge/` — `Method` value type (merge, squash or rebase) and the only merge-method parser, `ParseMethod`; the zero `Method` names none and is an error wherever a method is needed. `internal/config` parses saved preferences, `DEPFLOW_MERGE_METHOD` and `--merge-method` into it, and `githubcli` and `executor` take it without checking its spelling again.
- `internal/config/` — Viper-backed preferences in one user-owned YAML file, with global and host-qualified repository scopes: strict parsing and validation, inheritance, and writes through a lock and a temporary file.
- `internal/progress/` — mpb live progress tracker plus verbosity-filtered slog logger that writes above the bar.
- `internal/terminal/` — strips terminal control bytes from GitHub-sourced strings.
- Interfaces are defined at the consumer: `discovery.Source` lives in `internal/discovery`, and `executor.Operator` and `executor.Progress` in `internal/executor`; they are satisfied by the package-private types returned by `githubcli.NewClient()` and `progress.NewTracker()`.

## Conventions

- Go style: `.github/instructions/go.instructions.md` (applies to `*.go`, `go.mod`, `go.sum`).
- Errors wrapped with `fmt.Errorf("context: %w", err)`; logging via stdlib `log/slog` through `progress.NewLogger()`.
- Tests: table-driven with `t.Parallel()`; `stubExecutor` records `gh` args and returns canned JSON (`internal/githubcli`); the in-memory `githubtest.GitHub` (`internal/githubtest`) stands in for GitHub in discovery, executor and `cmd` tests: describe its state, timed changes included, and assert on the calls it records; executor tests run inside `synctest.Test` bubbles, where polls, grace periods, timeouts and the post-merge delay run on virtual time, so they assert exact durations; `cmd` tests run Cobra's `Execute()` with captured stdout.
- Docs: `README.md` is a landing page for people who have never heard of depflow, so keep it short. Document flags and behavior in the `docs/` page for the task (`setup`, `filtering`, `planning`, `executing`, `configuration`), in the words of `GLOSSARY.md`. When `plan` or `execute` output changes, remake the README's recording with `uv run docs/demo/record.py` (about six minutes, no GitHub access).
- Commits: Conventional Commits enforced by commitizen (`.cz.yaml`) via the pre-commit `commit-msg` hook. Version and CHANGELOG are managed by `cz bump` (GPG-signed annotated tags, `v$version` format).

## Gotchas

- The `verBumpChkr` workflow applies Commitizen's bump rules to unreleased commits and checks version-file consistency when a bump is required.
- Pre-commit and CI fail when total test coverage drops below the minimum in `scripts/test-coverage.sh`. When that happens, add tests; the minimum stays where it is.
- Set the golangci-lint version only in `.pre-commit-config.yaml`: `lint.yml` reads it from the `# frozen: vX.Y.Z` comment beside `rev`, so change the hash and the comment together.
- A major release also changes the module path: raise its `/vN` suffix in `go.mod`, every import and `docs/setup.md` (the `go install` command and the note below it), in a commit that lands before `cz bump`. `cz bump` doesn't do it, Go ignores a tag whose major differs from the path's, and `TestVersionMatchesModulePath` fails once the version is ahead.
- Releases: pushing a `v*` tag runs GoReleaser; `README.md`, `LICENSE` and `docs/*.md` ship inside the release archives, so keep them end-user-facing. The README's install command builds the archive name from `uname`, so it must match the name template in `.goreleaser.yaml`.
- Before running live `gh` commands in a shell, run `gh config set pager cat` to avoid interactive pager hangs (depflow's own wrapper already sets `GH_PAGER=""`).
- Anything printed from GitHub-derived data must pass through `internal/terminal` sanitization first.

## Agent skills

### Issue tracker

Issues are tracked in GitHub Issues for JakeTRogers/depflow via the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default five-role vocabulary: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: root `GLOSSARY.md` + `docs/adr/`. See `docs/agents/domain.md`.
