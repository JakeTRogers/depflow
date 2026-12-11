package cmd

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/internal/githubcli"
	"github.com/JakeTRogers/depflow/internal/githubtest"
	"github.com/JakeTRogers/depflow/internal/repo"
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
	_, err := discoverDependabotPRs(ctx, commandDeps{lister: lister}, &commandOptions{repo: "owner/repo", limit: defaultPullRequestLimit}, repo.MustParse("owner/repo", repo.DefaultHost))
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
	operator := githubtest.New()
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
			wantRepos: []string{"github.com/owner/repo"},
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

// commitWithDependencyTypes builds a Dependabot first commit whose metadata block lists one
// dependency of each given Dependabot dependency-type value.
func commitWithDependencyTypes(types ...string) string {
	var builder strings.Builder
	builder.WriteString("build(deps): bump dependencies\n\n---\nupdated-dependencies:\n")
	for index, dependencyType := range types {
		fmt.Fprintf(&builder, "- dependency-name: dep%d\n  dependency-type: %s\n", index, dependencyType)
	}
	builder.WriteString("...\n\nSigned-off-by: dependabot[bot] <support@github.com>")
	return builder.String()
}

// dependencyTypeFixture holds one Dependabot PR per dependency type: development (#31),
// production (#32), indirect (#33), unknown (#34, no commit metadata), and a grouped update of a
// development and a production dependency (#35).
func dependencyTypeFixture() *fakeLister {
	return &fakeLister{
		pullRequests: []githubcli.PullRequest{
			dependabotPullRequest(31, "Bump lodash from 4.17.20 to 4.17.21", "dependabot/npm_and_yarn/lodash-4.17.21", false),
			dependabotPullRequest(32, "Bump axios from 1.6.0 to 1.6.1", "dependabot/npm_and_yarn/axios-1.6.1", false),
			dependabotPullRequest(33, "Bump minimist from 1.2.5 to 1.2.6", "dependabot/npm_and_yarn/minimist-1.2.6", false),
			dependabotPullRequest(34, "Bump express from 4.18.1 to 4.18.2", "dependabot/npm_and_yarn/express-4.18.2", false),
			dependabotPullRequest(35, "Bump the npm group with 2 updates", "dependabot/npm_and_yarn/npm-5f1c2a9b7e", false),
		},
		commitMessages: map[int]string{
			31: commitWithDependencyTypes("direct:development"),
			32: commitWithDependencyTypes("direct:production"),
			33: commitWithDependencyTypes("indirect"),
			35: commitWithDependencyTypes("direct:development", "direct:production"),
		},
	}
}

func TestDependencyTypeFilterAppliesToEveryCommand(t *testing.T) {
	t.Parallel()

	excludedReasons := []string{
		"#32 Bump axios from 1.6.0 to 1.6.1 — dependency type \"production\" not in --dependency-type allow-list\n",
		"#33 Bump minimist from 1.2.5 to 1.2.6 — dependency type \"indirect\" not in --dependency-type allow-list\n",
		"#34 Bump express from 4.18.1 to 4.18.2 — dependency type \"unknown\" not in --dependency-type allow-list\n",
		"#35 Bump the npm group with 2 updates — dependency type \"production\" not in --dependency-type allow-list\n",
	}
	tests := []struct {
		name    string
		args    []string
		want    []string
		notWant []string
	}{
		{
			name:    "scan lists only matching PRs",
			args:    []string{"scan"},
			want:    []string{"Found 1 open Dependabot pull request(s)\n", "#31 Bump lodash"},
			notWant: []string{"#32 ", "#33 ", "#34 ", "#35 "},
		},
		{
			name: "plan excludes the rest with reasons",
			args: []string{"plan"},
			want: append([]string{"Planned order for 1 Dependabot pull request(s)\n", "Excluded by filters (4):\n"}, excludedReasons...),
		},
		{
			name: "execute excludes the rest with reasons",
			args: []string{"execute", "--dry-run"},
			want: append([]string{"Excluded by filters (4):\n", "Dry run: 1 PR(s) would be processed in this order:", "1. #31 "}, excludedReasons...),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			args := append([]string{"--repo", "owner/repo", "--dependency-type", "development"}, test.args...)
			run := runWithDeps(t, commandDeps{lister: dependencyTypeFixture()}, "", args...)
			if run.err != nil {
				t.Fatalf("Execute() error = %v", run.err)
			}
			for _, fragment := range test.want {
				if !strings.Contains(run.stdout, fragment) {
					t.Fatalf("stdout missing %q:\n%s", fragment, run.stdout)
				}
			}
			for _, fragment := range test.notWant {
				if strings.Contains(run.stdout, fragment) {
					t.Fatalf("stdout should not contain %q:\n%s", fragment, run.stdout)
				}
			}
		})
	}
}

func TestDependencyTypeFlagAcceptsRepeatedOrCommaSeparatedValues(t *testing.T) {
	t.Parallel()

	plan := func(args ...string) string {
		t.Helper()
		run := runWithDeps(t, commandDeps{lister: dependencyTypeFixture()}, "", append([]string{"--repo", "owner/repo", "plan"}, args...)...)
		if run.err != nil {
			t.Fatalf("Execute(%v) error = %v", args, run.err)
		}
		return run.stdout
	}

	want := plan("--dependency-type", "development,indirect")
	for _, fragment := range []string{"Planned order for 2 Dependabot pull request(s)\n", "#31 ", "#33 ", "Excluded by filters (3):\n"} {
		if !strings.Contains(want, fragment) {
			t.Fatalf("stdout missing %q:\n%s", fragment, want)
		}
	}
	for _, args := range [][]string{
		{"--dependency-type", "development", "--dependency-type", "indirect"},
		{"--dependency-type", " Development, INDIRECT "},
	} {
		if got := plan(args...); got != want {
			t.Fatalf("plan %v output:\n%s\nwant the --dependency-type development,indirect output:\n%s", args, got, want)
		}
	}
}

func TestDependencyTypeFilterIncludesUnknownOnlyWhenListed(t *testing.T) {
	t.Parallel()

	run := runWithDeps(t, commandDeps{lister: dependencyTypeFixture()}, "", "--repo", "owner/repo", "--dependency-type", "unknown", "scan")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}
	if !strings.Contains(run.stdout, "Found 1 open Dependabot pull request(s)\n\n#34 ") {
		t.Fatalf("scan should list only the unknown-type PR #34:\n%s", run.stdout)
	}
}

func TestDependencyTypeFlagRejectsInvalidValues(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"--dependency-type", "bogus", "scan"},
		{"plan", "--dependency-type", "development,bogus"},
		{"execute", "--dry-run", "--dependency-type=direct:development"},
		{"plan", "--dependency-type="},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()

			lister := dependencyTypeFixture()
			run := runWithDeps(t, commandDeps{lister: lister}, "", append([]string{"--repo", "owner/repo"}, args...)...)
			if run.err == nil {
				t.Fatalf("Execute() error = nil, want invalid --dependency-type error; stdout:\n%s", run.stdout)
			}
			for _, fragment := range []string{`for "--dependency-type" flag`, "must be production, development, indirect, or unknown"} {
				if !strings.Contains(run.err.Error(), fragment) {
					t.Fatalf("error = %q, want it to contain %q", run.err, fragment)
				}
			}
			if len(lister.limits) != 0 {
				t.Fatalf("ListOpenPullRequests() called with limits %v, want no discovery after an invalid flag", lister.limits)
			}
		})
	}
}

func TestPlanOutputOmitsPRsExcludedByDependencyType(t *testing.T) {
	t.Parallel()

	run := runWithDeps(t, commandDeps{lister: dependencyTypeFixture()}, "", "--repo", "owner/repo", "plan", "-o", "-", "--dependency-type", "development")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}
	if !strings.Contains(run.stdout, "\npick #31 ") {
		t.Fatalf("plan file missing pick for #31:\n%s", run.stdout)
	}
	for _, number := range []string{"#32 ", "#33 ", "#34 ", "#35 "} {
		if strings.Contains(run.stdout, number) {
			t.Fatalf("plan file should leave out %s excluded by a typed filter:\n%s", number, run.stdout)
		}
	}
}

func TestDependencyTypeFlagCompletesItsValues(t *testing.T) {
	t.Parallel()

	for _, command := range []string{"scan", "plan", "execute"} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()

			run := runWithDeps(t, commandDeps{}, "", "__complete", command, "--dependency-type", "")
			if run.err != nil {
				t.Fatalf("Execute() error = %v", run.err)
			}
			var names []string
			for line := range strings.SplitSeq(run.stdout, "\n") {
				name, description, ok := strings.Cut(line, "\t")
				if !ok {
					continue
				}
				if description == "" {
					t.Fatalf("completion %q has no description:\n%s", name, run.stdout)
				}
				names = append(names, name)
			}
			if want := []string{"production", "development", "indirect", "unknown"}; !reflect.DeepEqual(names, want) {
				t.Fatalf("completions = %v, want %v:\n%s", names, want, run.stdout)
			}
			if !strings.Contains(run.stdout, ":4\n") {
				t.Fatalf("completion directive should be NoFileComp (:4):\n%s", run.stdout)
			}
		})
	}
}
