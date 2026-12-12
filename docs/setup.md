# Setup

## Log in to GitHub

depflow does everything on GitHub through the [GitHub CLI](https://cli.github.com) (`gh`). Install it and run `gh auth login` as someone who can review and merge pull requests in your repository.

If you use a fine-grained token instead, give it these repository permissions:

| Permission | Access | Why |
| --- | --- | --- |
| Contents | Read and write | Merge PRs and delete their branches |
| Pull requests | Read and write | Approve PRs and ask Dependabot to rebase them |
| Actions | Read | Wait for post-merge CI |
| Commit statuses | Read | Wait for pre-merge checks |
| Dependabot alerts | Read | Optional: recognize [security updates](filtering.md#security-updates) |

GitHub has no fine-grained permission for check runs, so on a private repository a fine-grained token may not be able to read a PR's checks. Use `gh auth login` there.

## Install depflow

On macOS and Linux, this puts the latest release of `depflow` in the current folder:

```bash
gh release download -R github.com/JakeTRogers/depflow -p "depflow_$(uname)_$(uname -m).tar.gz" -O - |
  tar xz depflow
```

Run it as `./depflow`, or move it to a folder on your `PATH`, such as `~/.local/bin`, to run it as `depflow` from anywhere.

On Windows, download the `.zip` from the [releases page](https://github.com/JakeTRogers/depflow/releases), unpack it and put `depflow.exe` in a folder on your `PATH`.

There are builds for x86-64 and arm64 on all three systems. Every archive also contains the README, this documentation and the license.

With Go 1.27 or later, you can build the latest release from source instead:

```bash
go install github.com/JakeTRogers/depflow/v3@latest
```

Go puts `depflow` in `$GOBIN` if that is set, and in `$(go env GOPATH)/bin` if it isn't. Keep the `/v3`: without it, Go installs an old v1 release.

To check the version and platform, run `depflow version`:

```text
depflow 3.1.1 (linux/amd64)
```

## Choose a repository

Inside a clone, depflow works on the repository that `gh` infers from it. Anywhere else, name the repository:

```bash
depflow plan --repo owner/repo
```

If `gh` can't infer one, depflow stops and suggests `--repo`. `execute` always settles on the repository before it changes anything.

### GitHub Enterprise

depflow uses the login `gh` has for the repository's host, so it needs no token of its own:

| Where your repositories are | Log in with | Host to name |
| --- | --- | --- |
| GitHub Enterprise Cloud on github.com | `gh auth login` | None |
| GitHub Enterprise Cloud with data residency | `gh auth login --hostname acme.ghe.com` | `acme.ghe.com` |
| GitHub Enterprise Server | `gh auth login --hostname git.example.com` | `git.example.com` |

Include the host in `--repo`, or set `GH_HOST`:

```bash
depflow plan --repo acme.ghe.com/owner/repo
GH_HOST=acme.ghe.com depflow plan --repo owner/repo
```

Without a host, `owner/repo` is on `GH_HOST` when that is set, and on `github.com` when it isn't. That holds for every command and every request, so a run never mixes hosts. depflow doesn't fall back to `gh`'s own default host, even when it is the only one you're logged in to.

## Shell completion

depflow completes its commands and flags in Bash, Zsh and Fish:

```bash
source <(depflow completion bash)    # Bash
source <(depflow completion zsh)     # Zsh
depflow completion fish | source     # Fish
```

`execute --merge-method <TAB>` suggests the merge methods your repository allows, with a description of each where the shell can show one:

- It looks at the repository in `--repo`, or the one `gh` infers. Put `--repo` before `--merge-method`, because completion only sees what comes before the cursor.
- The lookup gets half a second. If it takes longer, or you're offline or not logged in, or the repository isn't known, all three methods are suggested.
- If the repository allows no method, nothing is suggested.
- These are only suggestions: `execute` [checks the method](configuration.md#what-depflow-checks) itself.

Configuration keys and `config set merge-method <TAB>` complete without a network connection. There, all three methods are always suggested, whatever the current repository allows.
