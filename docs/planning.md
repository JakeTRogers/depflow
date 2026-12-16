# Planning

`depflow plan` shows which PRs a run would merge and in which order. It never changes anything.

```text
ORDER  PR    BUCKET             ECOSYSTEM       DEPENDENCY        CHANGE  RELEASE        SECURITY
1      #212  ci                 github-actions  actions/checkout  patch   non-releasing  -
2      #208  developer-tooling  npm-and-yarn    eslint            patch   non-releasing  -
3      #215  patch              npm-and-yarn    zod               patch   releasing      -
4      #209  minor              npm-and-yarn    axios             minor   releasing      high
```

Each PR has its own row. Long names aren't shortened, and a missing value shows as `unknown`. If a PR has no dependency name, its title is shown instead. The `SECURITY` column appears only when a listed PR is a [security update](filtering.md#security-updates).

- `depflow plan --details` shows more of each PR: its full title, everything depflow worked out about it (ecosystem, change kind, release impact, grouping, dependency type, developer tooling and security), the reason for its place, and its URL.
- `depflow scan` lists every open Dependabot PR in PR-number order, with the same facts plus its author, branches and labels.

## The order

PRs are sorted by release impact, then by bucket. The same PRs always give the same order.

### 1. Release impact

PRs that don't call for a new release go first, so they are all merged before the first one that does. depflow tells them apart by the Conventional Commits type in the PR's title:

| Order | Release impact | Type in the title |
| --- | --- | --- |
| First | `non-releasing` | Any type not listed below, such as `build(deps)`, `ci(actions)` or `chore(deps-dev)` |
| Then | `unknown` | No type |
| Last | `releasing` | `feat`, `fix`, `perf`, `refactor`, or any type marked breaking with `!` |

If none of your Dependabot titles have a type, only the buckets matter.

### 2. Bucket

| Order | Bucket | Contents |
| --- | --- | --- |
| 1 | `ci` | GitHub Actions |
| 2 | `developer-tooling` | [Build, lint and test tools](#developer-tooling) |
| 3 | `patch` | Patch updates |
| 4 | `minor` | Minor updates |
| 5 | `grouped` | Grouped updates |
| 6 | `unknown` | Updates whose change kind is unknown |
| 7 | `major` | Major updates, and grouped updates that contain one |

CI and developer tooling go first, so that every later PR is tested by the updated pipeline. The other buckets run from lowest to highest risk.

A risky update doesn't go early just because it belongs to the pipeline: a major GitHub Actions update is in `major`, and a grouped one is in `grouped`. There is one exception. A grouped update of development dependencies only is in `developer-tooling`, unless it contains a major update.

### 3. Within a bucket

Security updates go first, the most severe at the top. They never move ahead of an earlier bucket or release impact. After that, the order is change kind, ecosystem, dependency name, title and PR number.

### Developer tooling

A PR counts as developer tooling when it updates a [development dependency](filtering.md#dependency-types), or when its dependency is named after a known tool such as `eslint`, `pytest`, `ruff` or `golangci-lint`. `plan --details` gives the reason: `development dependency`, the tool names that matched, or both.

Names matter because Dependabot reports every direct dependency as `production` for Go modules, GitHub Actions, pre-commit and Docker.

- Only whole parts of a name match, split at punctuation: `@vitest/coverage-v8` matches `vitest`, but `blackfriday` doesn't match `black`.
- The name comes from the PR's title. For a grouped update, it is the one dependency the title names, if any.
- Project paths, labels, group names and the rest of the title don't count. Neither does a name that depflow could only read from the branch.

This is a rule of thumb, not an assessment of risk. It is the same in `scan`, `plan` and `execute`.

## Edit the plan

To leave out a PR, bring back one that was left out by default, or change the order, edit the plan as you would a `git rebase -i`:

```bash
# Edit the plan, then run what you saved
depflow execute --edit

# Or save it, edit it, and run it later
depflow plan -o plan.txt
depflow execute --plan plan.txt
```

```text
repo github.com/owner/repo
#
# depflow plan, generated 2026-12-11T14:03:00Z
# Lines run top to bottom; reorder them to change the order.
#   pick, p          = process this PR
#   skip, s, drop, d = leave this PR alone (deleting the line also skips it)
# Save with no pick lines to abort.

pick #31 [ci] Bump actions/checkout from 7.0.0 to 7.0.1
pick #28 [patch] Bump golang.org/x/sys from 0.46.0 to 0.47.0
pick #22 [minor] Bump github.com/spf13/cobra from 1.9.0 to 1.10.2

# Not included by default. Change "skip" to "pick" to include:
skip #40 [major] Bump foo from 1.4.0 to 2.0.0  # change-kind "major" not in --change-kind allow-list
```

Only the first word and the PR number decide what happens. The bucket is there to [notice changes](#when-you-run-a-plan-file), so editing it doesn't move a PR, and the title is for you.

The `skip` lines at the end are PRs you didn't ask to leave out: major updates and drafts, when you didn't set `--change-kind` or `--include-drafts`, and PRs beyond `--limit`. PRs that your own filters leave out aren't in the file.

### The editor

`--edit` opens `$VISUAL`, then `$EDITOR`, then `vi` (`notepad` on Windows). It needs an interactive terminal, so use `plan -o` and `execute --plan` in scripts.

If the editor exits with an error, nothing runs. If depflow can't read what you saved, it keeps the file and prints its path, so that you can fix it and run it with `--plan`.

### Saving a plan

`plan -o FILE` (`--output`) writes the plan to a file instead of showing it, so it can't be combined with `--details`. Use `-` to write to stdout. An existing file is never replaced unless you add `--force`.

### When you run a plan file

Before it changes anything, depflow compares the file with the Dependabot PRs that are open now:

- **No longer open, or not from Dependabot:** depflow prints it as `Not processed` and leaves it alone. An old or hand-edited file can never merge anything but an open Dependabot PR.
- **Now in another bucket:** depflow warns you and goes ahead. Files from before the `infra-sensitive` bucket was removed still run, with this warning.
- **Now in `major`,** for example because Dependabot moved the PR to a new major version: depflow prints it as `Not processed` and leaves it alone. To merge it anyway, change its bucket in the file to `[major]`.
- **No bucket on the line:** the PR isn't checked for changes.
- **Not in the file:** for a saved plan, depflow says how many open Dependabot PRs the file doesn't mention, and leaves them alone.

The `repo` line must name the repository you're working on, host included. Files from older versions have no host there, so only the owner and name have to match.
