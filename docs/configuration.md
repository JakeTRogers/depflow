# Configuration

depflow has one preference to save: your merge method. Everything else is a flag on each run.

## Choose a merge method

| Value | What GitHub does | `gh` flag |
| --- | --- | --- |
| `merge` (default) | Creates a merge commit | `--merge` |
| `squash` | Squashes and merges | `--squash` |
| `rebase` | Rebases and merges | `--rebase` |

This has nothing to do with the `@dependabot rebase` comments that bring a PR's branch up to date.

```bash
depflow config set merge-method squash                                  # Everywhere
depflow config set merge-method squash --local                          # In the current repository
depflow config set merge-method rebase --repo github.com/acme/service   # In another repository
depflow execute --repo acme/service --merge-method merge                # For one run
```

depflow uses the first of these that is set:

1. `--merge-method`
2. The `DEPFLOW_MERGE_METHOD` environment variable
3. Your preference for the repository
4. Your global preference
5. `merge`

It applies to every kind of run, `--edit` and `--plan` included. Plan files don't store a merge method.

An empty or misspelled value is an error, not a reason to try the next in line. To stop using the environment variable, unset it. All values are checked before depflow contacts GitHub, and a mistake in your saved preferences has to be fixed before you can execute. A valid `--merge-method` does override a bad environment variable.

## What depflow checks

Before it changes the first PR, `execute` asks GitHub, for every PR in the plan, whether the repository allows the merge method and whether the base branch uses a [merge queue](#merge-queues). Only then does it print the method, in [its first line](executing.md#what-a-run-prints). `-v` adds where the method came from and which ones the repository allows. A dry run always prints where it came from. depflow asks again before it updates each PR and just before it approves it.

- **Method not allowed.** depflow stops, lists the methods that are allowed, and suggests a `--merge-method` to rerun with. It never switches by itself, even when only one method is allowed, and never turns to an admin merge to get around the rule. Keep your filters or `--plan` when you rerun.
- **No answer from GitHub.** depflow stops before changing anything.
- **Dry run.** A method that isn't allowed is still an error, but when GitHub can't be asked, depflow prints the plan with an `unverified` warning. If it doesn't know the repository either, your preference for that repository may not have been applied.

GitHub has the last word. Rulesets, linear history, permissions, conflicts and checks can all still block a merge, and a rule that changes during a run can stop it partway. What was merged before that stays merged.

### Merge queues

depflow doesn't support branches that use a merge queue, not even with `--admin`. A queue chooses its own merge method, and `gh` can't delete the PR's branch there.

To tell, depflow needs GitHub's `isMergeQueueEnabled` GraphQL field. On a GitHub Enterprise Server that doesn't have it, `execute` stops before changing anything.

## The config command

```bash
depflow config show                              # The merge method in use
depflow config show --repo acme/service          # The same, for a repository
depflow config show --local --show-origin        # With its source, scope and file
depflow config show --format json                # As JSON instead of YAML
depflow config get merge-method                  # Only the value
depflow config set merge-method squash           # Save a value
depflow config reset merge-method --local        # Use the global preference here again
depflow config reset --yes                       # Remove all global preferences
depflow config reset --yes --repo acme/service   # Remove all preferences for a repository
depflow config edit                              # Open the file in $VISUAL or $EDITOR
depflow config path                              # Print where the file is
```

Pick one scope per command:

| Flag | Scope |
| --- | --- |
| None, or `--global` | Every repository |
| `--repo [HOST/]OWNER/REPO` | That repository, on `GH_HOST` or `github.com` if you leave out the host |
| `--local` | The current repository, as `gh` sees it |

Only `--local` needs `gh`. The others work even when it isn't installed or logged in. None of them check whether a repository allows the method; `execute` does that.

- **`set`** saves only the value you give it, never one that comes from the environment, a flag or a default.
- **`reset`** removes a saved value, so that the next in line applies again. Other scopes keep theirs. Without a key it needs `--yes`; depflow never stops to ask, so scripts don't hang.
- **`edit`** opens the whole file, so it takes no scope. It checks a copy before replacing your file: if the copy has mistakes, or the file changed in the meantime, your file stays as it was. You can also use it to repair a broken file.

If you use [getRelease](https://github.com/JakeTRogers/getRelease), you'll recognize these commands.

## The configuration file

Every preference is in one YAML file of your own, never in a repository:

```yaml
version: 1
merge-method: squash
repositories:
  github.com/acme/service:
    merge-method: rebase
  git.example.com/acme/service:
    merge-method: merge
```

A repository's key is in lowercase and includes the host, so that repositories on GitHub.com and GitHub Enterprise Server can't be mixed up. `execute` looks up the repository it is working on, from `--repo` or from `gh`.

| System | Location |
| --- | --- |
| Linux | `$XDG_CONFIG_HOME/depflow/config.yaml`, or `~/.config/depflow/config.yaml` |
| macOS | `~/Library/Application Support/depflow/config.yaml` |
| Windows | `%AppData%\depflow\config.yaml` |

`--config PATH` uses another file **instead of** this one. You can do without the default file, but a file you name has to exist, unless `config set`, `reset` or `edit` is about to create it.

Unknown keys, an unsupported `version` and a file that can't be read are all errors. New files can be read only by you, where the system supports that.

depflow saves through a temporary copy and holds a lock next to the file (`config.yaml.lock`), so that two commands can't undo each other's changes. If a crash leaves the lock behind, make sure no other `depflow config` is running, then delete it.
