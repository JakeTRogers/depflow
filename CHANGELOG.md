## v3.3.1 (2027-01-01)

### Fix

- **deps**: bump github.com/vbauerster/mpb/v8 from 8.16.3 to 8.17.0 (#81)
- **deps**: bump github.com/go-viper/mapstructure/v2 from 2.5.0 to 2.6.0 (#82)
- **deps**: bump github.com/vbauerster/cupwriter from 0.0.5 to 0.0.6 (#79)

## v3.3.0 (2026-12-15)

### Feature

- **execute**: print each PR's result as it finishes
- **execute**: print a run's steps with -v and its log with -vv
- mark status lines with an emoji and a color

### Fix

- strip C1 control characters from GitHub text
- **execute**: finish a run whose output is closed early
- **execute**: redraw the progress bar from the start of the line
- **execute**: don't take Ctrl+C for a timeout
- **execute**: write log lines when stderr is not a terminal

### Refactor

- **githubcli**: tell what went wrong apart from the PR

## v3.2.1 (2026-12-12)

### Fix

- accept repository owners with an underscore

### Refactor

- use current Go idioms
- **agents**: drop the generic Go style file

## v3.2.0 (2026-12-12)

### Feature

- publish arm64 builds

### Fix

- let go install fetch current releases
- keep gh's stderr out of the JSON depflow decodes

## v3.1.1 (2026-12-11)

### Fix

- **executor**: fail a PR whose Dependabot rebase request is ignored

## v3.1.0 (2026-12-11)

### Feature

- **cmd**: show release impact in scan and plan output
- **planner**: order non-releasing PRs before releasing ones
- **dependabot**: classify release impact from the title's commit type

### Fix

- place resume hint's execute flags after the subcommand

## v3.0.1 (2026-12-11)

### Fix

- **githubcli**: report the cancellation that kills a running gh

### Refactor

- **executor**: move the merge preflight out of cmd
- parse the merge method once into merge.Method
- **merge**: add the merge.Method value type

## v3.0.0 (2026-12-11)

### BREAKING CHANGE

- a bare --repo OWNER/REPO now targets GH_HOST when set,
otherwise github.com, instead of gh's own default host. On GitHub
Enterprise Server, set GH_HOST or pass --repo HOST/OWNER/REPO.

### Feature

- **filter**: add --dependency-type allow-list filter

### Fix

- **executor**: own run outcomes and name them as the glossary does
- send every gh call to one host for a bare OWNER/REPO

### Refactor

- **selection**: select PRs for every command in one module
- **executor**: test the waits on synctest virtual time
- **discovery**: classify PRs fully in one discovery module
- **planfile**: move plan file resolution into planfile.Resolve

## v2.4.0 (2026-12-09)

### Feature

- classify developer tooling by Dependabot dependency type

### Fix

- read Dependabot alerts from the PR's host without --repo

## v2.3.3 (2026-11-25)

### Fix

- **deps**: bump github.com/spf13/pflag from 1.0.10 to 1.1.0

## v2.3.2 (2026-11-25)

### Fix

- **deps**: bump github.com/vbauerster/mpb/v8 from 8.16.1 to 8.16.3 (#33)
- **deps**: bump go.yaml.in/yaml/v3 from 3.0.5 to 3.0.6 (#34)

### Refactor

- adopt modern Go idioms after the 1.27 upgrade
- **agents**: remove CLAUDE.md pointer to AGENTS.md

## v2.3.1 (2026-10-04)

### Fix

- **deps**: bump github.com/go-viper/mapstructure/v2 from 2.4.0 to 2.5.0
- **deps**: bump github.com/vbauerster/mpb/v8 from 8.16.0 to 8.16.1

## v2.3.0 (2026-10-04)

### Feature

- **execute**: add --skip-failed to continue past PR-specific failures
- mark PRs that fix open Dependabot security alerts
- **execute**: write a resume plan when execution stops early
- **filter**: accept dependabot.yml ecosystem names and warn on typos

### Fix

- **cmd**: tighten argument validation and gh error messages
- **cmd**: show FILE placeholders in plan and execute help
- **plan**: refuse to overwrite an existing plan file
- **dependabot**: read only the update list in grouped PR bodies
- **dependabot**: match risk keywords on whole name segments
- **executor**: handle merge commits that start no post-merge CI
- **cmd**: apply --limit in processing order
- **planfile**: hold back picks that became major since planning
- **dependabot**: stop treating commit SHAs as semantic versions
- **dependabot**: parse titles with repeated commit scopes
- **dependabot**: classify requirement-range version updates
- **executor**: pin merges to the CI-verified head commit

## v2.2.1 (2026-09-29)

### Fix

- prevent path-based dependency misclassification

## v2.2.0 (2026-09-29)

### Feature

- add configurable merge methods and repository preferences

## v2.1.0 (2026-09-26)

### Feature

- **execute**: add editable plan files (--edit, --plan, plan -o)

## v2.0.2 (2026-09-07)

### Fix

- **deps**: bump github.com/vbauerster/mpb/v8 from 8.12.1 to 8.16.0

## v2.0.1 (2026-07-03)

### Fix

- **cli**: add shell completion for --change-kind values

## v2.0.0 (2026-07-03)

### BREAKING CHANGE

- `-M`/`--include-major` is removed.

### Feature

- replace -M with --change-kind and add classification filters
- **execute**: surface per-check and timing detail during waits

### Fix

- report change=major for grouped PRs with a body-only major bump

## v1.2.1 (2026-06-21)

### Fix

- **deps**: bump github.com/vbauerster/mpb/v8 from 8.12.0 to 8.12.1

## v1.2.0 (2026-04-11)

### Feature

- **execute**: add --admin flag to bypass branch protection rules

## v1.1.0 (2026-03-30)

### Feature

- add --include-major flag that is disabled by default to plan and execute sub commands
- **execute**: add PR approval step and ApprovePullRequest to Operator interface

## v1.0.0 (2026-03-29)

### Feature

- initial release of depflow CLI to automate dependabot pull request workflows
