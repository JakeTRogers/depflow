package cmd

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/internal/githubcli"
)

// developmentCommitMessage is the first commit of a real Dependabot PR (JakeTRogers/testDependabot#48),
// trimmed of release-note links.
const developmentCommitMessage = `build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group

Bumps the ci group with 1 update: [ruff](https://github.com/astral-sh/ruff).

---
updated-dependencies:
- dependency-name: ruff
  dependency-version: 0.15.9
  dependency-type: direct:development
  update-type: version-update:semver-patch
  dependency-group: ci
...

Signed-off-by: dependabot[bot] <support@github.com>`

// developmentPRFixture holds a Dependabot development dependency (#21), a production patch whose
// name once matched an infra-sensitive keyword (#22), and a non-Dependabot PR (#23).
func developmentPRFixture() *fakeLister {
	feature := dependabotPullRequest(23, "Feature work", "feature/work", false)
	feature.Author.Login = "octocat"
	return &fakeLister{
		pullRequests: []githubcli.PullRequest{
			dependabotPullRequest(21, "build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group", "dependabot/uv/ci-afcc854bc3", false),
			dependabotPullRequest(22, "Bump @aws-sdk/client-s3 from 3.600.0 to 3.600.1", "dependabot/npm_and_yarn/aws-sdk/client-s3-3.600.1", false),
			feature,
		},
		commitMessages: map[int]string{21: developmentCommitMessage},
	}
}

func TestScanShowsDependencyType(t *testing.T) {
	t.Parallel()

	lister := developmentPRFixture()
	run := runWithDeps(t, commandDeps{lister: lister}, "", "--repo", "owner/repo", "scan")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}

	for _, fragment := range []string{
		"classification: ecosystem=uv change=patch grouped=yes type=development dev-tooling=yes security=unknown\n",
		"classification: ecosystem=npm-and-yarn change=patch grouped=no type=unknown dev-tooling=no security=unknown\n",
	} {
		if !strings.Contains(run.stdout, fragment) {
			t.Fatalf("stdout missing %q:\n%s", fragment, run.stdout)
		}
	}
	if strings.Contains(run.stdout, "infra-sensitive") {
		t.Fatalf("stdout should not mention infra-sensitive:\n%s", run.stdout)
	}
	if want := [][]int{{21, 22}}; !reflect.DeepEqual(lister.commitCalls, want) {
		t.Fatalf("commit message requests = %v, want %v (Dependabot PRs only, one call)", lister.commitCalls, want)
	}
}

func TestPlanPlacesDevelopmentDependencyAsDeveloperTooling(t *testing.T) {
	t.Parallel()

	run := runWithDeps(t, commandDeps{lister: developmentPRFixture()}, "", "--repo", "owner/repo", "plan", "--details")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}

	for _, fragment := range []string{
		"1. #21 [developer-tooling] build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group\n" +
			"   signals: ecosystem=uv change=patch grouped=yes type=development dev-tooling=yes security=unknown\n",
		"   reason: grouped update of development dependencies only\n",
		"2. #22 [patch] Bump @aws-sdk/client-s3 from 3.600.0 to 3.600.1\n",
	} {
		if !strings.Contains(run.stdout, fragment) {
			t.Fatalf("stdout missing %q:\n%s", fragment, run.stdout)
		}
	}
}

func TestDiscoveryTreatsUnreadableCommitMetadataAsUnknown(t *testing.T) {
	t.Parallel()

	lister := developmentPRFixture()
	lister.commitErr = errors.New("GraphQL: boom")
	run := runWithDeps(t, commandDeps{lister: lister}, "", "--repo", "owner/repo", "scan")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}
	// The ruff keyword still marks #21 as developer tooling without its dependency type.
	if want := "classification: ecosystem=uv change=patch grouped=yes type=unknown dev-tooling=yes security=unknown\n"; !strings.Contains(run.stdout, want) {
		t.Fatalf("stdout missing %q:\n%s", want, run.stdout)
	}
}

func TestDiscoveryStopsWhenCancelledWhileReadingCommitMetadata(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	lister := developmentPRFixture()
	lister.commitErr = context.Canceled
	_, err := discoverDependabotPRs(ctx, commandDeps{lister: lister}, &commandOptions{repo: "owner/repo", limit: defaultPullRequestLimit})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestDiscoverySkipsCommitMessagesWithoutDependabotPRs(t *testing.T) {
	t.Parallel()

	lister := developmentPRFixture()
	lister.pullRequests = lister.pullRequests[2:]
	run := runWithDeps(t, commandDeps{lister: lister}, "", "--repo", "owner/repo", "scan")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}
	if len(lister.commitCalls) != 0 {
		t.Fatalf("commit message requests = %v, want none", lister.commitCalls)
	}
}

func TestExecutePlanFileAcceptsRetiredInfraSensitiveBucket(t *testing.T) {
	t.Parallel()

	path := writeTestPlan(t,
		"repo owner/repo",
		"pick #22 [infra-sensitive] Bump @aws-sdk/client-s3 from 3.600.0 to 3.600.1",
		"pick #21 [developer-tooling] ruff",
	)
	operator := &fakeExecuteOperator{}
	run := runWithDeps(t, commandDeps{lister: developmentPRFixture(), operator: operator}, "", "--repo", "owner/repo", "execute", "--plan", path, "--dry-run")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}

	for _, fragment := range []string{
		"Warning: #22 is now [patch], was [infra-sensitive] when planned\n",
		"Dry run: 2 PR(s) would be processed in this order:",
		"1. #22 [patch]",
		"2. #21 [developer-tooling]",
	} {
		if !strings.Contains(run.stdout, fragment) {
			t.Fatalf("stdout missing %q:\n%s", fragment, run.stdout)
		}
	}
	assertOperatorUnused(t, operator)
}

func TestDiscoveryReadsCommitMetadataFromThePullRequestsHost(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		args      []string
		url       string
		wantRepos []string
	}{
		{
			name:      "inferred repository uses the host in the PR URL",
			url:       "https://ghe.example.com/Owner/Repo/pull/21",
			wantRepos: []string{"ghe.example.com/owner/repo"},
		},
		{
			name:      "explicit --repo is kept",
			args:      []string{"--repo", "owner/repo"},
			url:       "https://ghe.example.com/owner/repo/pull/21",
			wantRepos: []string{"owner/repo"},
		},
		{
			name: "unparseable PR URL skips the request",
			url:  "https://ghe.example.com/owner/repo",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			lister := developmentPRFixture()
			lister.pullRequests[0].URL = test.url
			lister.pullRequests = lister.pullRequests[:1]
			run := runWithDeps(t, commandDeps{lister: lister}, "", append(test.args, "scan")...)
			if run.err != nil {
				t.Fatalf("Execute() error = %v", run.err)
			}
			if !reflect.DeepEqual(lister.commitRepos, test.wantRepos) {
				t.Fatalf("commit metadata repos = %v, want %v", lister.commitRepos, test.wantRepos)
			}
		})
	}
}
