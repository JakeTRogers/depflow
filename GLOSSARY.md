# depflow

depflow takes a repository's open Dependabot pull requests, orders them by whether they call for a release and then from lowest to highest risk, and merges them one at a time, waiting for CI before and after each merge.

## Language

### Repositories

**Repository**:
The GitHub repository a run targets, identified by its host, owner and name.
_Avoid_: repo, project

### Pull requests

**Dependabot PR**:
An open pull request authored by Dependabot. It is the only kind of pull request depflow will ever process.
_Avoid_: update PR, bot PR

**Backlog**:
Every open **Dependabot PR** in a **Repository**, before any filter applies. A **plan** is the part of it that one run will process.
_Avoid_: queue, pile

**Ecosystem**:
The Dependabot package ecosystem a PR updates, such as `go-modules`, `npm-and-yarn`, or `github-actions`.
_Avoid_: package manager, language

**Grouped update**:
A Dependabot PR that updates several dependencies at once on behalf of a Dependabot group.
_Avoid_: grouped summary PR, group PR, multi-dependency PR

**Update list**:
The dependencies and version ranges that a grouped update's description says it changes. Versions mentioned in its bundled release notes or changelogs are not part of it.
_Avoid_: changelog, release notes

**Lead dependency**:
The single dependency named in a PR's title. A grouped update titled only by its group name has none.
_Avoid_: primary package, main dependency

**Change kind**:
The semantic-version impact of a PR: patch, minor, major, or unknown. A grouped update whose update list contains a major bump has change kind major.
_Avoid_: bump type, update type, severity

**Commit type**:
The Conventional Commits type that prefixes a Dependabot PR's title, such as `fix`, `build`, or `ci`. A title without such a prefix has none.
_Avoid_: commit prefix, PR type

**Release impact**:
Whether merging a PR calls for a new release of the **Repository**, judged from its **commit type**: releasing for `feat`, `fix`, `perf`, `refactor`, or any type marked breaking with `!`; non-releasing for any other type; unknown without a commit type. It is unrelated to the **change kind**, which describes the dependency's own version change.
_Avoid_: version bump, bump type, release type

**Commit update**:
A PR that moves a dependency from one commit SHA to another rather than between versions. Its change kind is unknown.
_Avoid_: SHA bump

**Security update**:
A Dependabot PR that updates a package with an open Dependabot alert in the same ecosystem.
_Avoid_: security fix, vulnerability PR

**Dependency type**:
How the manifest declares the dependency a PR updates, as Dependabot reports it in the PR's first commit: production, development, or indirect; unknown when that report is missing or unreadable. A grouped update is development only when every dependency in it is.
_Avoid_: dependency scope, dependency group

**Development dependency**:
A dependency whose manifest declares it for development only, such as an npm `devDependencies` entry or a Poetry dev group member.
_Avoid_: dev dependency (ambiguous with the developer-tooling hint), dev dep

**Keyword hint**:
A keyword match on the lead dependency's name that marks a PR with a developer-tooling hint. It is a heuristic, not an assessment, and the fallback for ecosystems whose dependency type never says development.
_Avoid_: risk hint, risk score

**Developer-tooling hint**:
The mark that a PR updates a build, lint, or test tool, so it should be merged before the PRs that tool validates. A development dependency or a keyword hint sets it.
_Avoid_: dev dependency, low-risk hint

**Classification**:
Everything depflow infers about a PR: its ecosystem, dependencies, change kind, grouping, dependency type, developer-tooling hint, security status, and **release impact**.
_Avoid_: metadata, signals

### Planning

**Bucket**:
The processing stage that sets a PR's place within its **release impact** group of the **plan**. The ci and developer-tooling buckets run first so every later PR is validated against the updated pipeline; the rest run from lowest to highest risk: patch, minor, grouped, unknown, major. Risk outranks sequencing: a major or grouped PR belongs to the riskiest of those buckets even when it is also a ci or developer-tooling update. The one exception is a grouped update of development dependencies only, which belongs to developer-tooling unless it contains a major bump.
_Avoid_: tier, category, priority, risk level

**Plan**:
The ordered list of Dependabot PRs that one run will process: non-releasing PRs first, then those of unknown **release impact**, then releasing ones, each group in **bucket** order.
_Avoid_: queue, schedule

**Plan file**:
The editable text form of a plan, with one pick or skip line per PR.
_Avoid_: todo list, script

**Resume plan file**:
A plan file that depflow writes when a run stops early or sets PRs aside. It lists the PRs that are still unmerged.
_Avoid_: retry file, checkpoint

**Bucket drift**:
A picked PR whose current bucket differs from the bucket recorded for it in the plan file.

### Execution

**Processing**:
The full per-PR cycle: bring the branch up to date, wait for pre-merge checks, approve, merge, then wait for post-merge CI.
_Avoid_: handling, landing

**Dependabot rebase**:
Asking Dependabot to bring its own PR branch up to date with the base branch. Dependabot acknowledges a request it accepts; one it never acknowledges has been ignored and will not bring the branch up to date. It is unrelated to the rebase merge method.
_Avoid_: rebase (on its own), branch update

**Pre-merge checks**:
The status checks that must pass on a PR's head commit before it is merged.
_Avoid_: PR CI, tests

**Post-merge CI**:
The workflow runs triggered on the base branch by a PR's merge commit.
_Avoid_: main CI, push CI

**Merge method**:
How GitHub combines a PR into its base branch: merge, squash, or rebase.
_Avoid_: merge strategy, merge mode

**Merge preference**:
A saved merge method at global or repository scope.
_Avoid_: merge setting, default method

**Merge policy**:
What GitHub allows when merging a PR: the **merge methods** its repository enables, and whether a merge queue manages its base branch.
_Avoid_: merge permissions, merge rules

**Merge preflight**:
The check, before any PR in the **plan** is modified, that the **merge policy** allows the run's **merge method** for the repository and for every planned PR.
_Avoid_: preflight check, merge validation

**Merge guard**:
A repeat of the **merge policy** check for one PR during its **processing**, so that a policy change made during the run stops it before it merges.
_Avoid_: just-in-time guard, re-check

**Admin merge**:
A merge that uses admin privileges to bypass branch protection, including failed pre-merge checks.
_Avoid_: force merge, override

### Outcomes

**Excluded**:
Removed by a filter before entering the plan.
_Avoid_: skipped, filtered out

**Deferred**:
Planned, but left for a later run because the run's limit was reached. In a plan file it is written as a Skipped line.
_Avoid_: over limit, not planned, cut

**Skipped**:
Marked with a skip line in a plan file, so the run leaves it alone.
_Avoid_: dropped, excluded

**Not processed**:
Picked in a plan file but rejected when the run starts, because it is no longer an open Dependabot PR or its bucket drifted to major.
_Avoid_: skipped, rejected

**Closed during run**:
A planned PR that is no longer open when the run reaches it. The run does not process it, and it is not a failure.
_Avoid_: skipped, not processed

**Merged, post-merge CI failed**:
A PR that merged, but whose post-merge CI then failed. It is left out of the resume plan.
_Avoid_: failed, set aside

**Set aside**:
Failed during processing in a run that continues past failures.
_Avoid_: skipped, ignored

**Not attempted**:
Never reached because the run stopped early.
_Avoid_: skipped, pending
