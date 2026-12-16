# Executing

`depflow execute` merges the PRs of the [plan](planning.md), one at a time. It approves and merges them as you, with your `gh` login.

To see the order and the merge method without changing anything, start with a dry run:

```bash
depflow execute --dry-run
```

## What happens to each PR

1. **Update.** If the branch is behind its base branch, depflow asks Dependabot to rebase it and waits.
2. **Wait for the pre-merge checks** to pass.
3. **Look again.** The PR must have no conflicts, be up to date, and still be at the commit whose checks passed.
4. **Approve and merge** exactly that commit (`gh pr merge --match-head-commit`), then delete the branch.
5. **Wait for post-merge CI** on the base branch before starting the next PR. The last PR has no next one, so depflow doesn't wait after it.

The [merge method](configuration.md#what-depflow-checks) is checked before the first PR, and again in steps 1 and 3. A PR that someone closes or merges during the run is left alone, and doesn't count as a failure.

### Waiting for a Dependabot rebase

depflow comments `@dependabot rebase` on the PR. Dependabot reacts with a 👍 when it accepts the request, but sometimes it ignores one without a word.

- **Accepted:** depflow waits for the branch to be up to date, for up to `--check-timeout`.
- **No reaction within a minute:** the PR fails right away. The next run asks again.

depflow never uses GitHub's **Update branch** button instead. That adds a commit of its own to the branch, after which Dependabot stops managing the PR.

### Waiting for pre-merge checks

GitHub can take a moment to register the checks for a new commit, so depflow doesn't trust the first answer:

- A PR that reports **no checks** gets 30 seconds before depflow decides it has no CI and goes on.
- After a **Dependabot rebase or any other new commit**, passed checks aren't trusted until 30 seconds have gone by.
- Every new commit starts the 30 seconds again.

### Waiting for post-merge CI

depflow follows the workflow runs that the merge commit started on the base branch. It ignores `dynamic` runs, which GitHub manages itself, such as Dependabot's own update jobs.

If no run starts within 2 minutes, for example because path filters skipped every workflow, depflow warns you and goes on. It waits those 2 minutes even if the branch has had no such runs lately, because that doesn't prove it has no workflows. With `--require-post-merge-ci`, no run is a failure instead.

## What a run prints

A run prints one line for each PR, as soon as it is done with it, and the totals at the end:

```text
🔄 Merging 5 Dependabot PRs in acme/storefront (merge method: merge)
⚪ Excluded by filters: #198
✅ #212 ci(actions): bump actions/checkout from 7.0.0 to 7.0.1
✅ #208 chore(deps-dev): bump eslint from 9.39.1 to 9.39.2
🔴 #215 fix(deps): bump zod from 4.1.12 to 4.1.13: check "test" failed

📊 Summary: 2 merged, 1 failed (#215), 2 not attempted (#209, #203)
📝 To continue, run: depflow execute --plan /tmp/depflow-resume-3203710875.txt
   #215 is listed first. To leave it out, change its line to skip.
🔴 Error: run stopped at PR #215
```

| Marker | What became of the PR |
| --- | --- |
| ✅ | It merged, and its post-merge CI passed if depflow waited for it |
| ⚪ | It was closed or merged by someone else during the run |
| 🔴 | It failed, or it merged but its post-merge CI failed. The line says why |

In a terminal, each of these lines also has a color, which you can [turn off](README.md#color).

The results, the excluded PRs, the summary and the command to continue go to stdout, so `depflow execute > run.txt` keeps them all. It also keeps what depflow says about a plan that has [changed since it was written](planning.md#when-you-run-a-plan-file), warnings included. The first line, all other warnings, errors and the [live progress](#progress-and-logs) go to stderr.

A run merges its PRs even when nothing reads its output any more, as with `depflow execute | head -1`. When it's done, it reports on stderr that it couldn't write to stdout, and exits with an error code. If it also [stopped early](#continue-where-it-stopped), the command to continue goes to stderr too.

## When a PR fails

depflow stops at the first failure and exits with an error code. PRs that were already merged stay merged. With `--skip-failed`, it sets aside a PR that fails for a reason of its own and goes on with the next:

| Set aside with `--skip-failed` | Always stops the run |
| --- | --- |
| Failed or timed-out checks | Failed post-merge CI |
| A merge conflict | A merge method that isn't allowed, or a merge queue |
| A Dependabot rebase that is ignored or takes too long | A refused approval or merge |
| A branch that has fallen behind again | A failed request to GitHub |
| A new commit after the checks passed | `Ctrl+C` or `SIGTERM` |

A run that set any PR aside still exits with an error code.

### Continue where it stopped

When a run stops early or sets PRs aside, the summary names the PRs it didn't attempt. depflow also saves a **resume plan** in your system's temporary folder and prints the command that runs it:

```text
📝 To continue, run: depflow execute --skip-failed --plan /tmp/depflow-resume-123456789.txt
   #215, #209 are listed first. To leave one out, change its line to skip.
```

- The file holds every PR that failed without being merged, and after those every PR that wasn't attempted, each group in its original order.
- The command repeats the `--repo`, `--config`, verbosity, merge-method, `--admin`, `--skip-failed`, timing and CI flags you used, so the new run behaves the same.
- On Windows the command is written for PowerShell, and elsewhere for POSIX shells.

## Merge despite failed checks

`--admin` uses your admin rights to merge past branch protection (`gh pr merge --admin`). depflow still waits for every check to finish. Then it prints one warning that names every failed check, approves the PR and merges it.

GitHub doesn't say which checks are policy and which are tests, so `--admin` gets past **all** failed pre-merge checks. You see the warning even without `-v`.

## Progress and logs

In a terminal, two lines of live progress go to stderr, with everything else that a run prints above them. When stderr goes somewhere else, such as a file, a pipe or a CI job, depflow leaves out the live progress and writes the rest as it happens. `Ctrl+C` or `SIGTERM` ends the run promptly, even in the middle of a wait, and the summary still prints.

Wherever depflow prints text from GitHub, such as the title of a PR or the name of a check, it strips terminal control characters first.

| Flag | What it adds |
| --- | --- |
| `--show-checks` | What each wait is for: which checks or runs are pending or have failed, or how far a branch is behind |
| `--show-timing` | How long the current wait has taken, and after its title, how long each PR took: `✅ #208 <title> (43s)` |
| `-v` | The details of the run: why each PR was excluded, where the merge method comes from, which methods the repository allows, and the order of the PRs. Then each step of a PR: a Dependabot rebase requested and accepted, the checks passed, the merge and the post-merge CI. In a dry run, the reason for each place in the order (`-v` is short for `--verbose`) |
| `-vv` | The same details, and the debug log in place of the steps, with the time of every step and warning |

## Flags

| Flag | Default | What it does |
| --- | --- | --- |
| `--dry-run` | | Shows the order and changes nothing |
| `--edit` | | [Opens the plan in your editor](planning.md#edit-the-plan) first |
| `--plan FILE` | | Runs a [saved plan](planning.md#edit-the-plan), or one from stdin with `-` |
| `--merge-method METHOD` | [Your preference](configuration.md) | `merge`, `squash` or `rebase`, for this run |
| `--skip-failed` | | [Sets aside](#when-a-pr-fails) PRs that fail and goes on |
| `--admin` | | [Merges despite failed checks](#merge-despite-failed-checks) |
| `--poll-interval` | `30s` | Time between looks at GitHub while waiting (at least `5s`) |
| `--check-timeout` | `30m` | Longest wait for a Dependabot rebase, and separately for the checks |
| `--post-merge-delay` | `10s` | Time between a merge and the first look at post-merge CI |
| `--post-merge-timeout` | `30m` | Longest wait for post-merge CI |
| `--require-post-merge-ci` | | Fails when a merge starts no workflow runs |

Every time must be greater than zero, and both timeouts must be longer than `--poll-interval`.

`execute` also takes the [filter flags](filtering.md#filters). `--plan` can't be combined with those, with `--limit` or with `--edit`, because the file already says which PRs to merge.
