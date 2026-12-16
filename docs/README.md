# depflow documentation

New to depflow? Start with the [README](../README.md).

| Page | What it covers |
| --- | --- |
| [Setup](setup.md) | Installing, logging in, choosing a repository, GitHub Enterprise, shell completion |
| [Filtering](filtering.md) | Choosing which Dependabot PRs to include |
| [Planning](planning.md) | The order PRs are merged in, and how to change it |
| [Executing](executing.md) | What happens to each PR, what happens when one fails, and every `execute` flag |
| [Configuration](configuration.md) | Choosing a merge method and saving it |

## Commands

| Command | What it does | What it changes |
| --- | --- | --- |
| `depflow scan` | Lists every open Dependabot PR with everything depflow knows about it | Nothing |
| `depflow plan` | Shows which PRs a run would merge, in order | Nothing |
| `depflow execute` | Merges the planned PRs, one at a time | Your repository |
| `depflow config` | Shows and saves your merge method | Your configuration file |
| `depflow completion` | Prints a [shell completion](setup.md#shell-completion) script | Nothing |
| `depflow version` | Prints the version and platform | Nothing |

Add `--help` to any command to list its flags.

## Flags for every command

| Flag | What it does |
| --- | --- |
| `--repo [HOST/]OWNER/REPO` | [Chooses the repository](setup.md#choose-a-repository) |
| `--limit N` | [Limits how many PRs](filtering.md#limit) are included (default: 100) |
| `--config PATH` | Uses [another configuration file](configuration.md#the-configuration-file) |
| `-v`, `--verbose` | Shows [more of a run](executing.md#progress-and-logs): `-v` for its details and steps, `-vv` for the debug log |

The filter flags that `scan`, `plan` and `execute` share are listed in [Filtering](filtering.md#filters).

## Color

Every command starts the lines that matter most, such as a result, a warning or an error, with an emoji. In a terminal it prints them in color too. To turn color off, set the environment variable `NO_COLOR` to any value that isn't empty, or `TERM` to `dumb`. The emoji stay either way.

## Examples

```bash
depflow scan --repo owner/repo --limit 25
depflow plan --repo owner/repo --dependency-type development
depflow execute --repo owner/repo --dry-run --change-kind all
depflow execute --repo owner/repo --require-label dependencies --exclude-label do-not-merge
depflow execute --repo owner/repo --edit --dry-run
depflow execute --repo owner/repo --show-checks --show-timing -v
depflow execute --repo owner/repo --poll-interval 15s --check-timeout 10m -vv
```
