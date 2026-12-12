<h1 align="center">depflow</h1>

<p align="center"><strong>Merge your Dependabot backlog one PR at a time, lowest impact first.</strong></p>

<p align="center">
  <a href="https://github.com/JakeTRogers/depflow/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/JakeTRogers/depflow"></a>
  <a href="https://github.com/JakeTRogers/depflow/actions/workflows/test.yml"><img alt="Tests" src="https://github.com/JakeTRogers/depflow/actions/workflows/test.yml/badge.svg?branch=main"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-orange"></a>
  <img alt="Linux, macOS, Windows" src="https://img.shields.io/badge/Linux%20%7C%20macOS%20%7C%20Windows-555">
</p>

<p align="center"><img alt="Terminal recording. depflow plan lists five Dependabot PRs in merge order. depflow execute --edit opens that list in an editor, where one PR is moved to the top and another is skipped. depflow then merges the other four, one at a time." src="docs/demo/demo.svg" width="100%"></p>

depflow puts your open Dependabot PRs [in order](docs/planning.md#the-order), lets you edit the plan like a `git rebase -i`, then merges them one by one, waiting for CI before and after each merge.

## Try it

You need the [GitHub CLI](https://cli.github.com), logged in. That's all.

```bash
# Download depflow into this folder (macOS and Linux)
gh release download -R github.com/JakeTRogers/depflow -p "depflow_$(uname)_$(uname -m).tar.gz" -O - |
  tar xz depflow

# See the plan. This changes nothing.
./depflow plan --repo OWNER/REPO

# Approve and merge it, as you
./depflow execute --repo OWNER/REPO
```

On Windows, or to run it as `depflow` from anywhere, see [Setup](docs/setup.md#install-depflow).

On GitHub Enterprise, Cloud(GHEC) or Server, depflow uses your `gh` login there too. If your company has its own GitHub address, put it first: `--repo acme.ghe.com/OWNER/REPO`. [More about GitHub Enterprise](docs/setup.md#github-enterprise).

## Make the plan yours

`depflow execute --edit` opens the plan in your editor. Reorder the lines, change `pick` to `skip`, save, and it merges what you kept.

```text
pick #209 [minor] fix(deps): bump axios from 1.11.0 to 1.12.0  # security: high
pick #212 [ci] ci(actions): bump actions/checkout from 7.0.0 to 7.0.1
skip #203 [minor] fix(deps): bump express from 5.1.0 to 5.2.1
```

## Safe by default

- **Dependabot only.** Nobody else's pull requests are ever touched.
- **Majors wait for you.** Major updates stay out until you ask for them.
- **CI before and after.** Any CI that runs must pass on the PR, then on your base branch, before the next PR starts. [If none runs](docs/executing.md#waiting-for-pre-merge-checks), depflow goes on.
- **Stops at the first failure** and saves a file to resume from.
- **Nothing to set up on GitHub.** No app, no workflow, no extra token.

## I want to…

| | Run |
| --- | --- |
| Merge security updates only | `depflow execute --security-only` |
| Merge development dependencies only | `depflow execute --dependency-type development` |
| Include major updates | `depflow execute --change-kind all` |
| Keep going when one PR fails | `depflow execute --skip-failed` |
| Squash instead of merge | `depflow execute --merge-method squash` |

**[Documentation](docs/README.md)** · [Contributing](CONTRIBUTING.md) · [MIT license](LICENSE)
