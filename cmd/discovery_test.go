package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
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

// classifiedGitHub holds a grouped development dependency (#21), a production dependency with an
// open high-severity alert (#22), a non-Dependabot PR (#23), and a production dependency without
// an alert (#24), each with passing checks. Every Dependabot PR's classification needs its first
// commit or the alerts.
func classifiedGitHub() *githubtest.GitHub {
	passing := []githubtest.Check{{Name: "ci", Conclusion: "success"}}
	fake := githubtest.New()
	for _, pr := range []githubtest.PR{
		{Number: 21, Title: "build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group", HeadRefName: "dependabot/uv/ci-afcc854bc3", FirstCommitMessage: developmentCommitMessage},
		{Number: 22, Title: "Bump axios from 1.6.0 to 1.6.1", HeadRefName: "dependabot/npm_and_yarn/axios-1.6.1", FirstCommitMessage: commitWithDependencyTypes("direct:production")},
		{Number: 23, Title: "Feature work", Author: "octocat", HeadRefName: "feature/work"},
		{Number: 24, Title: "Bump express from 4.18.1 to 4.18.2", HeadRefName: "dependabot/npm_and_yarn/express-4.18.2", FirstCommitMessage: commitWithDependencyTypes("direct:production")},
	} {
		pr.Checks = passing
		fake.AddPR(pr)
	}
	fake.AddAlert(githubcli.DependabotAlert{Ecosystem: "npm", Package: "axios", Severity: "high"})
	fake.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "success"})
	return fake
}

func TestCommandsActOnTheClassificationDiscoveryReads(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		args       []string
		want       []string
		wantMerged []string
	}{
		{
			name: "scan",
			args: []string{"scan"},
			want: []string{
				"Found 3 open Dependabot pull request(s)\n\n#21 build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group\n",
				"classification: ecosystem=uv change=patch release=non-releasing grouped=yes type=development dev-tooling=yes security=no\n",
				"classification: ecosystem=npm-and-yarn change=patch release=unknown grouped=no type=production dev-tooling=no security=high\n",
			},
		},
		{
			name: "plan",
			args: []string{"plan", "--details"},
			want: []string{
				"1. #21 [developer-tooling] build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group\n" +
					"   signals: ecosystem=uv change=patch release=non-releasing grouped=yes type=development dev-tooling=yes security=no\n",
				"   reason: grouped update of development dependencies only\n",
				"#22 [patch] Bump axios from 1.6.0 to 1.6.1\n" +
					"   signals: ecosystem=npm-and-yarn change=patch release=unknown grouped=no type=production dev-tooling=no security=high\n",
			},
		},
		{
			name: "execute",
			args: []string{"-v", "execute", "--dependency-type", "production", "--security-only"},
			want: []string{
				"Excluded by filters: #21, #24\n",
				"#21 build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group — dependency type \"development\" not in --dependency-type allow-list\n",
				"#24 Bump express from 4.18.1 to 4.18.2 — not a security update (--security-only)\n",
			},
			wantMerged: []string{"merge #22"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			fake := classifiedGitHub()
			run := runWithDeps(t, commandDeps{lister: fake, operator: fake}, "", append([]string{"--repo", "owner/repo"}, test.args...)...)
			if run.err != nil {
				t.Fatalf("Execute() error = %v", run.err)
			}
			for _, fragment := range test.want {
				if !strings.Contains(run.stdout, fragment) {
					t.Fatalf("stdout missing %q:\n%s", fragment, run.stdout)
				}
			}
			if strings.Contains(run.stdout, "Feature work") {
				t.Fatalf("stdout should not list the non-Dependabot PR:\n%s", run.stdout)
			}
			var merged []string
			for _, call := range fake.Calls(githubtest.OpMerge) {
				merged = append(merged, call.String())
			}
			if !reflect.DeepEqual(merged, test.wantMerged) {
				t.Fatalf("merges = %v, want %v", merged, test.wantMerged)
			}
		})
	}
}

func TestSecurityOnlyRequiresReadableAlerts(t *testing.T) {
	t.Parallel()

	fakeWith := func(url string, alertsErr error) *githubtest.GitHub {
		fake := githubtest.New()
		fake.AddPR(githubtest.PR{Number: 10, Title: "Bump lodash from 4.17.20 to 4.17.21", URL: url, HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21"})
		fake.Fail(githubtest.OpListAlerts, 0, alertsErr)
		return fake
	}

	tests := []struct {
		name       string
		fake       *githubtest.GitHub
		args       []string
		wantErr    string
		wantStdout string
	}{
		{
			name:    "unreadable alerts fail --security-only",
			fake:    fakeWith("", errors.New("HTTP 403")),
			args:    []string{"--repo", "owner/repo", "plan", "--security-only"},
			wantErr: "--security-only needs read access to the repository's Dependabot alerts: HTTP 403",
		},
		{
			name:    "an unknown repository fails --security-only",
			fake:    fakeWith("https://ghe.example.com/pr/10", nil),
			args:    []string{"plan", "--security-only"},
			wantErr: "--security-only needs the repository's Dependabot alerts, but its host could not be determined; pass --repo",
		},
		{
			name:       "unreadable alerts leave security unknown otherwise",
			fake:       fakeWith("", errors.New("HTTP 403")),
			args:       []string{"--repo", "owner/repo", "scan"},
			wantStdout: "security=unknown\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			run := runWithDeps(t, commandDeps{lister: test.fake}, "", test.args...)
			if test.wantErr != "" {
				if run.err == nil || run.err.Error() != test.wantErr {
					t.Fatalf("error = %v, want %q", run.err, test.wantErr)
				}
				return
			}
			if run.err != nil {
				t.Fatalf("Execute() error = %v", run.err)
			}
			if !strings.Contains(run.stdout, test.wantStdout) {
				t.Fatalf("stdout missing %q:\n%s", test.wantStdout, run.stdout)
			}
			if strings.Contains(run.stdout+run.stderr, "HTTP 403") {
				t.Fatalf("output should not mention the tolerated alerts error:\n%s%s", run.stdout, run.stderr)
			}
		})
	}
}

func TestCancelledDiscoveryOmitsTheRepoHint(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	fake := githubtest.New()
	fake.AddPR(githubtest.PR{Number: 10, Title: "Bump lodash from 4.17.20 to 4.17.21"})

	cmd := newRootCommand(commandDeps{lister: fake})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"scan"})
	err := cmd.ExecuteContext(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if strings.Contains(err.Error(), "--repo") {
		t.Fatalf("error = %q, want no --repo hint for a cancelled run", err)
	}
}

func TestFailedDiscoverySuggestsRepoOnlyWhenItWasNotGiven(t *testing.T) {
	t.Parallel()

	plan := writeTestPlan(t, "repo github.com/owner/repo", "pick #10")
	tests := []struct {
		name     string
		args     []string
		wantHint bool
	}{
		{name: "scan without --repo", args: []string{"scan"}, wantHint: true},
		// execute --plan resolves the repository through gh before discovery lists its PRs.
		{name: "execute --plan without --repo", args: []string{"execute", "--plan", plan}, wantHint: true},
		{name: "scan with --repo", args: []string{"--repo", "owner/repo", "scan"}},
		{name: "execute --plan with --repo", args: []string{"--repo", "owner/repo", "execute", "--plan", plan}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			deps := commandDeps{lister: &fakeLister{err: errors.New("HTTP 502")}, resolver: &fakeRepoResolver{repo: "owner/repo"}}
			run := runWithDeps(t, deps, "", test.args...)
			if run.err == nil || !strings.Contains(run.err.Error(), "HTTP 502") {
				t.Fatalf("error = %v, want the failed PR list", run.err)
			}
			if got := strings.Contains(run.err.Error(), rerunWithRepoFlagHint); got != test.wantHint {
				t.Fatalf("error = %q, hint present = %v, want %v", run.err, got, test.wantHint)
			}
		})
	}
}
