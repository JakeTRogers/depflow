# Filtering

Filters choose which Dependabot PRs a command includes. `scan`, `plan` and `execute` share them, so you can preview a selection before you merge it:

```bash
depflow plan --ecosystem npm --skip-grouped
depflow execute --ecosystem npm --skip-grouped
```

By default, `plan` and `execute` leave out **major updates** and **drafts**. `scan` always shows both.

## Filters

| Flag | What it includes |
| --- | --- |
| `--change-kind KIND` | These [change kinds](#change-kinds) (default: `patch,minor,unknown`; not for `scan`) |
| `--include-drafts` | Drafts too (not for `scan`) |
| `--security-only` | Only [security updates](#security-updates) |
| `--dependency-type TYPE` | Only these [dependency types](#dependency-types) |
| `--dependency TEXT` | Only dependencies with this text in their name |
| `--exclude-dependency TEXT` | No dependencies with this text in their name |
| `--ecosystem NAME` | Only these [ecosystems](#ecosystems) |
| `--exclude-ecosystem NAME` | None of these ecosystems |
| `--require-label LABEL` | Only PRs with **all** of these labels |
| `--exclude-label LABEL` | No PRs with **any** of these labels |
| `--skip-grouped` | No grouped updates |

To give a flag several values, repeat it or separate them with commas. Upper and lower case don't matter.

`plan` lists the PRs it leaves out under `Excluded by filters`, each with its reason. `execute` gives only their numbers, and their titles and reasons with `-v`. If that is all of them, `execute` prints `Nothing to do after applying filters.` and changes nothing. `scan` leaves PRs out without listing them.

If there are no Dependabot PRs at all, every command prints `No open Dependabot pull requests found.`

## Change kinds

The change kind is how far the dependency's version moves: `patch`, `minor` or `major`. It is `unknown` when the PR's title has no versions to compare, as with most grouped updates and updates from one commit to another. Use `all` to include every kind.

A grouped update counts as `major` when any update in its list is major. depflow reads that list from the PR's description: Dependabot's `Updates … from A to B` lines and its `Package | From | To` table. Versions mentioned in the release notes and changelogs below it don't count.

## Dependency types

| Type | The dependency is |
| --- | --- |
| `production` | Declared for production use |
| `development` | Declared for development only |
| `indirect` | Not declared, but needed by one that is |
| `unknown` | Of a type that couldn't be read |

The type comes from the `updated-dependencies` block that Dependabot writes in a PR's first commit message. It is `unknown` when the block is missing or unreadable, or when GitHub doesn't return the message. `scan` and `plan --details` show it as, for example, `type=development`.

- `--dependency-type development` limits a run to development dependencies.
- A grouped update is `development` only if **every** dependency in it is. A group that mixes development and production dependencies is left out.
- PRs of `unknown` type are left out too, unless you list `unknown`.
- For pip's `requirements*.txt` files, Dependabot reports `development` only when the file's path contains `dev`, as in `requirements-dev.txt`. Everything else, such as `requirements-test.txt`, is `production`.

## Ecosystems

Use the name from `dependabot.yml` or the one depflow shows. `-` and `_` are interchangeable.

| In `dependabot.yml` | In depflow |
| --- | --- |
| `npm` | `npm-and-yarn` |
| `gomod` | `go-modules` |
| `mix` | `hex` |
| `gitsubmodule` | `submodules` |

`pnpm` and `yarn` also mean `npm-and-yarn`, `go` means `go-modules`, and `actions` means `github-actions`.

If a name matches no open Dependabot PR, depflow warns on stderr and lists the ecosystems it did find.

## Security updates

A PR is a security update when it updates a package that has an open Dependabot alert. That package can be the one in the PR's title or any in a grouped update's list. depflow reads the alerts once per run.

| Where | How it shows |
| --- | --- |
| `scan` and `plan --details` | `security=high` (the alert's severity), `security=no` or `security=unknown` |
| `plan` | A `SECURITY` column, when any listed PR is a security update |
| Plan files | `# security: high` at the end of the line |

- **Matching.** The alert's ecosystem must match the PR's. Upper and lower case don't matter in package names, and in Python names neither does the choice of `-`, `_` or `.` (PEP 503).
- **Monorepos.** Directories aren't compared, so an update in one directory can match an alert about another.
- **Access.** Repository admins can read alerts, and so can people given access to security alerts. A fine-grained token needs read access to Dependabot alerts.
- **Without access,** every PR shows `security=unknown` and everything else works as usual. Only `--security-only` fails, because it would have to guess.

## Limit

`--limit N` includes at most N PRs (default: 100). Filters apply first, so a PR that is left out doesn't count. depflow looks through at most 1,000 open pull requests.

- `plan` and `execute` keep the N PRs that would be merged first, and say how many more there are. [Plan files](planning.md#edit-the-plan) list those as `skip` lines.
- `scan` keeps the N lowest PR numbers.
