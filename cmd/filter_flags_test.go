package cmd

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
)

func TestPlanCommandSkipsDraftsByDefault(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump lodash from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
				BaseRefName: "main",
				IsDraft:     true,
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "plan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "Excluded by filters (1):") {
		t.Fatalf("plan output missing excluded section for draft PR: %q", stdout)
	}
	if !strings.Contains(stdout, "draft PR (use --include-drafts to include)") {
		t.Fatalf("plan output missing draft exclusion reason: %q", stdout)
	}
}

func TestPlanCommandIncludeDraftsFlagIncludesDrafts(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump lodash from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
				BaseRefName: "main",
				IsDraft:     true,
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "plan", "--include-drafts")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if strings.Contains(stdout, "Excluded by filters") {
		t.Fatalf("plan output should not exclude drafts with --include-drafts: %q", stdout)
	}
	if !strings.Contains(stdout, "Planned order for 1 Dependabot pull request(s)") {
		t.Fatalf("plan output missing planned draft PR: %q", stdout)
	}
}

func TestScanCommandAlwaysShowsDrafts(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump lodash from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
				BaseRefName: "main",
				IsDraft:     true,
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "scan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "Found 1 open Dependabot pull request(s)") {
		t.Fatalf("scan output should always include draft PRs: %q", stdout)
	}
}

func TestExecuteCommandSkipsDraftsByDefault(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump lodash from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
				BaseRefName: "main",
				IsDraft:     true,
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "-v", "execute", "--dry-run")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "draft PR (use --include-drafts to include)") {
		t.Fatalf("execute output missing draft exclusion reason: %q", stdout)
	}
	if !strings.Contains(stdout, noEligiblePRsMessage) {
		t.Fatalf("execute output should report nothing to do: %q", stdout)
	}
}

func TestPlanCommandEcosystemAllowList(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump lodash from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
				BaseRefName: "main",
			},
			{
				Number:      2,
				Title:       "Bump actions/cache from 4.2.0 to 4.2.1",
				URL:         "https://example.test/pr/2",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				HeadRefName: "dependabot/github_actions/actions/cache-4.2.1",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "plan", "--ecosystem=github-actions")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "Planned order for 1 Dependabot pull request(s)") {
		t.Fatalf("plan output should only include the github-actions PR: %q", stdout)
	}
	if !strings.Contains(strings.Join(strings.Fields(stdout), " "), "#2 ci github-actions actions/cache patch") {
		t.Fatalf("plan output missing allow-listed ecosystem PR: %q", stdout)
	}
	if !strings.Contains(stdout, `ecosystem "npm-and-yarn" not in --ecosystem allow-list`) {
		t.Fatalf("plan output missing ecosystem exclusion reason: %q", stdout)
	}
}

func TestPlanCommandRequireAndExcludeLabel(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump lodash from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}, {Name: "go"}},
				HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
				BaseRefName: "main",
			},
			{
				Number:      2,
				Title:       "Bump react from 18.3.0 to 18.3.1",
				URL:         "https://example.test/pr/2",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}, {Name: "do-not-merge"}},
				HeadRefName: "dependabot/npm_and_yarn/react-18.3.1",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "plan", "--require-label=dependencies", "--exclude-label=do-not-merge")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "Planned order for 1 Dependabot pull request(s)") {
		t.Fatalf("plan output should only include PR #1: %q", stdout)
	}
	if !strings.Contains(stdout, `label "do-not-merge" excluded by --exclude-label`) {
		t.Fatalf("plan output missing label exclusion reason: %q", stdout)
	}
}

func TestPlanCommandSkipGrouped(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      8,
				Title:       "Bump the frontend group with 2 updates",
				URL:         "https://example.test/pr/8",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				HeadRefName: "dependabot/npm_and_yarn/group-frontend-deps",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "plan", "--skip-grouped")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "grouped update excluded by --skip-grouped") {
		t.Fatalf("plan output missing skip-grouped exclusion reason: %q", stdout)
	}
}

func TestPlanCommandLimitAppliesAfterFilteringNotBeforeIt(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump left-pad from 1.0.0 to 1.0.1",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				HeadRefName: "dependabot/npm_and_yarn/left-pad-1.0.1",
				BaseRefName: "main",
				IsDraft:     true,
			},
			{
				Number:      2,
				Title:       "Bump right-pad from 1.0.0 to 1.0.1",
				URL:         "https://example.test/pr/2",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				HeadRefName: "dependabot/npm_and_yarn/right-pad-1.0.1",
				BaseRefName: "main",
				IsDraft:     true,
			},
			{
				Number:      3,
				Title:       "Bump lodash from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/3",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "--limit", "1", "plan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "Planned order for 1 Dependabot pull request(s)") {
		t.Fatalf("plan output should still find the eligible PR beyond the two drafts: %q", stdout)
	}
	if !strings.Contains(strings.Join(strings.Fields(stdout), " "), "#3 patch npm-and-yarn lodash patch") {
		t.Fatalf("plan output missing the eligible PR #3, --limit should apply after filtering: %q", stdout)
	}
}

func TestPlanCommandInvalidChangeKindReturnsError(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{}

	_, err := executeTestCommand(t, lister, "plan", "--change-kind=bogus")
	if err == nil {
		t.Fatal("expected error for invalid --change-kind value")
	}
	if !strings.Contains(err.Error(), `invalid --change-kind value "bogus"`) {
		t.Fatalf("error = %v, want invalid change-kind message", err)
	}
}

func TestEcosystemFlagsWarnWhenNothingMatches(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		args       []string
		wantStderr []string
		wantPlan   string
	}{
		{
			name:       "allow-list typo",
			args:       []string{"--ecosystem", "npn", "plan"},
			wantStderr: []string{`Warning: --ecosystem "npn" matches no open Dependabot PRs (ecosystems found: github-actions, npm-and-yarn)`},
			wantPlan:   "Planned order for 0 Dependabot pull request(s)",
		},
		{
			name:       "deny-list typo excludes nothing",
			args:       []string{"--exclude-ecosystem", "github_action", "plan"},
			wantStderr: []string{`Warning: --exclude-ecosystem "github_action" matches no open Dependabot PRs`},
			wantPlan:   "#13",
		},
		{
			name:     "dependabot.yml names match without warning",
			args:     []string{"--ecosystem", "npm", "--exclude-ecosystem", "github_actions", "plan"},
			wantPlan: "#10",
		},
		{
			name:       "scan warns too",
			args:       []string{"--ecosystem", "cargo", "scan"},
			wantStderr: []string{`Warning: --ecosystem "cargo"`},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			run := runWithDeps(t, commandDeps{lister: planFileFixture()}, "", append([]string{"--repo", "owner/repo"}, test.args...)...)
			if run.err != nil {
				t.Fatalf("Execute() error = %v", run.err)
			}
			for _, fragment := range test.wantStderr {
				if !strings.Contains(run.stderr, fragment) {
					t.Fatalf("stderr missing %q:\n%s", fragment, run.stderr)
				}
			}
			if len(test.wantStderr) == 0 && run.stderr != "" {
				t.Fatalf("stderr = %q, want no warning", run.stderr)
			}
			if strings.Contains(run.stdout, "Warning") {
				t.Fatalf("warning leaked to stdout:\n%s", run.stdout)
			}
			if test.wantPlan != "" && !strings.Contains(run.stdout, test.wantPlan) {
				t.Fatalf("stdout missing %q:\n%s", test.wantPlan, run.stdout)
			}
		})
	}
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
			name: "execute excludes the rest, with reasons for -v",
			args: []string{"-v", "execute", "--dry-run"},
			want: append([]string{"Excluded by filters: #32, #33, #34, #35\n", "Dry run: 1 PR would be processed in this order:", "1. #31 "}, excludedReasons...),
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

	tests := []struct {
		args    []string
		invalid string
	}{
		{args: []string{"--dependency-type", "bogus", "scan"}, invalid: "bogus"},
		{args: []string{"plan", "--dependency-type", "development,bogus"}, invalid: "bogus"},
		{args: []string{"execute", "--dry-run", "--dependency-type=direct:development"}, invalid: "direct:development"},
	}
	for _, test := range tests {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			t.Parallel()

			lister := dependencyTypeFixture()
			run := runWithDeps(t, commandDeps{lister: lister}, "", append([]string{"--repo", "owner/repo"}, test.args...)...)
			want := fmt.Sprintf("invalid --dependency-type value %q (want production, development, indirect, unknown)", test.invalid)
			if run.err == nil || run.err.Error() != want {
				t.Fatalf("Execute() error = %v, want %q", run.err, want)
			}
			if len(lister.limits) != 0 {
				t.Fatalf("ListOpenPullRequests() called with limits %v, want no discovery after an invalid flag", lister.limits)
			}
		})
	}
}

func TestEmptyDependencyTypeFlagFiltersNothing(t *testing.T) {
	t.Parallel()

	run := runWithDeps(t, commandDeps{lister: dependencyTypeFixture()}, "", "--repo", "owner/repo", "--dependency-type=", "scan")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}
	if !strings.Contains(run.stdout, "Found 5 open Dependabot pull request(s)\n") {
		t.Fatalf("scan should list every PR:\n%s", run.stdout)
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

func TestSecurityOnlyRejectedWithPlanFile(t *testing.T) {
	t.Parallel()

	path := writeTestPlan(t, "repo owner/repo", "pick #10")
	run := runWithDeps(t, commandDeps{lister: planFileFixture()}, "", "--repo", "owner/repo", "--security-only", "execute", "--plan", path)
	if run.err == nil || !strings.Contains(run.err.Error(), "flag --security-only cannot be used with --plan") {
		t.Fatalf("error = %v, want --plan conflict", run.err)
	}
}
