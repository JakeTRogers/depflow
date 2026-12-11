package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/discovery"
	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type fakeLister struct {
	pullRequests []githubcli.PullRequest
	err          error
	repo         string
	limit        int
	limits       []int
	respectLimit bool
	// commitMessages answers FirstCommitMessages.
	commitMessages map[int]string
}

// ListOpenDependabotAlerts reports no open alerts. Tests of security updates use githubtest.
func (f *fakeLister) ListOpenDependabotAlerts(context.Context, repo.Repository) ([]githubcli.DependabotAlert, error) {
	return nil, nil
}

func (f *fakeLister) FirstCommitMessages(_ context.Context, _ repo.Repository, numbers []int) (map[int]string, error) {
	messages := make(map[int]string, len(numbers))
	for _, number := range numbers {
		if message, ok := f.commitMessages[number]; ok {
			messages[number] = message
		}
	}
	return messages, nil
}

func (f *fakeLister) ListOpenPullRequests(_ context.Context, repository repo.Repository, limit int) ([]githubcli.PullRequest, error) {
	f.repo = repository.String()
	f.limit = limit
	f.limits = append(f.limits, limit)
	if f.err != nil {
		return nil, f.err
	}

	pullRequests := append([]githubcli.PullRequest(nil), f.pullRequests...)
	if f.respectLimit && limit < len(pullRequests) {
		return pullRequests[:limit], nil
	}

	return pullRequests, nil
}

func executeTestCommand(t *testing.T, lister discovery.Source, args ...string) (string, error) {
	t.Helper()

	cmd := newRootCommand(commandDeps{lister: lister})
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetArgs(args)

	err := cmd.Execute()
	return stdout.String(), err
}

func TestVersionCommandOutput(t *testing.T) {
	t.Parallel()

	stdout, err := executeTestCommand(t, &fakeLister{}, "version")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	want := "depflow " + version + " (" + runtime.GOOS + "/" + runtime.GOARCH + ")"
	if !strings.Contains(stdout, want) {
		t.Fatalf("version output %q does not contain %q", stdout, want)
	}
}

func TestScanCommandFiltersDependabotPRs(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      42,
				Title:       "Bump github.com/golangci/golangci-lint from 1.58.0 to 1.59.0",
				URL:         "https://example.test/pr/42",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/go_modules/github.com/golangci/golangci-lint-1.59.0",
				BaseRefName: "main",
			},
			{
				Number:      77,
				Title:       "Feature work",
				URL:         "https://example.test/pr/77",
				Author:      githubcli.PullRequestAuthor{Login: "octocat"},
				HeadRefName: "feature/work",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "--repo", "owner/repo", "--limit", "25", "scan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if lister.repo != "github.com/owner/repo" {
		t.Fatalf("repo = %q, want github.com/owner/repo", lister.repo)
	}
	if lister.limit < 25 {
		t.Fatalf("limit = %d, want at least 25", lister.limit)
	}
	if !strings.Contains(stdout, "#42 Bump github.com/golangci/golangci-lint from 1.58.0 to 1.59.0") {
		t.Fatalf("scan output missing Dependabot PR: %q", stdout)
	}
	if strings.Contains(stdout, "Feature work") {
		t.Fatalf("scan output should not include non-Dependabot PRs: %q", stdout)
	}
	if !strings.Contains(stdout, "classification: ecosystem=go-modules change=minor release=unknown grouped=no type=unknown dev-tooling=yes") {
		t.Fatalf("scan output missing classification details: %q", stdout)
	}
}

func TestScanCommandAppliesLimitAfterFiltering(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		respectLimit: true,
		pullRequests: []githubcli.PullRequest{
			{
				Number:      200,
				Title:       "Feature work",
				URL:         "https://example.test/pr/200",
				Author:      githubcli.PullRequestAuthor{Login: "octocat"},
				HeadRefName: "feature/work",
				BaseRefName: "main",
			},
			{
				Number:      150,
				Title:       "Maintenance cleanup",
				URL:         "https://example.test/pr/150",
				Author:      githubcli.PullRequestAuthor{Login: "hubot"},
				HeadRefName: "chore/cleanup",
				BaseRefName: "main",
			},
			{
				Number:      7,
				Title:       "Bump github.com/pkg/errors from 0.8.1 to 0.9.1",
				URL:         "https://example.test/pr/7",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/go_modules/github.com/pkg/errors-0.9.1",
				BaseRefName: "main",
			},
			{
				Number:      3,
				Title:       "Bump github.com/google/uuid from 1.5.0 to 1.5.1",
				URL:         "https://example.test/pr/3",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/go_modules/github.com/google/uuid-1.5.1",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "--repo", "owner/repo", "--limit", "1", "scan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if strings.Contains(stdout, "No open Dependabot pull requests found.") {
		t.Fatalf("scan output incorrectly reported an empty result: %q", stdout)
	}
	if !strings.Contains(stdout, "#3 Bump github.com/google/uuid from 1.5.0 to 1.5.1") {
		t.Fatalf("scan output missing the lowest-numbered Dependabot PR after filtering: %q", stdout)
	}
	if strings.Contains(stdout, "#7 Bump github.com/pkg/errors from 0.8.1 to 0.9.1") {
		t.Fatalf("scan output should truncate after deterministic sorting: %q", stdout)
	}
	if len(lister.limits) == 0 || lister.limits[len(lister.limits)-1] <= 1 {
		t.Fatalf("ListOpenPullRequests limits = %v, want a request larger than the user limit", lister.limits)
	}
	if lister.limit != lister.limits[len(lister.limits)-1] {
		t.Fatalf("final recorded limit = %d, want %d", lister.limit, lister.limits[len(lister.limits)-1])
	}
}

func TestPlanCommandOrdersPRs(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      5,
				Title:       "Bump lodash in the frontend group",
				URL:         "https://example.test/pr/5",
				Author:      githubcli.PullRequestAuthor{Login: "app/dependabot"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/npm_and_yarn/packages-a599cde353",
				BaseRefName: "main",
			},
			{
				Number:      2,
				Title:       "Bump github.com/google/uuid from 1.5.0 to 1.5.1",
				URL:         "https://example.test/pr/2",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/go_modules/github.com/google/uuid-1.5.1",
				BaseRefName: "main",
			},
			{
				Number:      1,
				Title:       "Bump actions/cache from 4.2.0 to 4.2.1",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/github_actions/actions/cache-4.2.1",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "plan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	compact := strings.Join(strings.Fields(stdout), " ")
	first := strings.Index(compact, "1 #1 ci github-actions actions/cache patch")
	second := strings.Index(compact, "2 #2 patch go-modules github.com/google/uuid patch")
	third := strings.Index(compact, "3 #5 grouped npm-and-yarn lodash (frontend group) unknown")
	if first == -1 || second == -1 || third == -1 {
		t.Fatalf("plan output missing expected order markers: %q", stdout)
	}
	if first >= second || second >= third {
		t.Fatalf("plan output order is not deterministic: %q", stdout)
	}
	if strings.Contains(stdout, "signals:") || strings.Contains(stdout, "reason:") || strings.Contains(stdout, "url:") {
		t.Fatalf("default plan should not include detailed records: %q", stdout)
	}
	stdout, err = executeTestCommand(t, lister, "plan", "--details")
	if err != nil {
		t.Fatalf("Execute() with --details error = %v", err)
	}
	first = strings.Index(stdout, "1. #1 [ci]")
	second = strings.Index(stdout, "2. #2 [patch]")
	third = strings.Index(stdout, "3. #5 [grouped]")
	if first == -1 || second <= first || third <= second {
		t.Fatalf("detailed output must preserve the compact order: %q", stdout)
	}
	if !strings.Contains(stdout, "reason: grouped update sorts after simple low-risk updates") {
		t.Fatalf("plan output missing grouped rationale: %q", stdout)
	}
	if strings.Contains(stdout, "Excluded by filters") {
		t.Fatalf("plan output should not render excluded section when no major PRs exist: %q", stdout)
	}
	if !strings.Contains(stdout, "signals: ecosystem=npm-and-yarn change=unknown release=unknown grouped=yes type=unknown dev-tooling=no") {
		t.Fatalf("plan output missing grouped signal details: %q", stdout)
	}
	if !strings.Contains(stdout, "dependency: lodash (frontend group)") {
		t.Fatalf("plan output missing grouped dependency summary: %q", stdout)
	}
}

func TestPlanCommandGroupedSummaryWithoutParseableVersionsRemainsIncluded(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{{
			Number:      13,
			Title:       "Bump the npm_and_yarn group with 2 updates",
			Body:        "Updates dependencies to the latest versions.",
			URL:         "https://example.test/pr/13",
			Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
			Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
			HeadRefName: "dependabot/npm_and_yarn/group-frontend-deps",
			BaseRefName: "main",
		}},
	}

	stdout, err := executeTestCommand(t, lister, "plan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "Planned order for 1 Dependabot pull request(s)") {
		t.Fatalf("plan output missing grouped summary plan header: %q", stdout)
	}
	if !strings.Contains(strings.Join(strings.Fields(stdout), " "), "1 #13 grouped npm-and-yarn npm and yarn group unknown") {
		t.Fatalf("plan output missing included grouped summary PR: %q", stdout)
	}
	if strings.Contains(stdout, "Excluded by filters") {
		t.Fatalf("plan output should not exclude grouped summaries without parseable versions: %q", stdout)
	}
	if strings.Contains(stdout, noOpenDependabotPRsMessage) {
		t.Fatalf("plan output incorrectly reported no PRs: %q", stdout)
	}
}

func TestPlanCommandExcludesMajorUpdatesByDefault(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump actions/cache from 4.2.0 to 4.2.1",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/github_actions/actions/cache-4.2.1",
				BaseRefName: "main",
			},
			{
				Number:      9,
				Title:       "Bump the npm_and_yarn group with 2 updates",
				Body:        "Updates `next` from 14.2.0 to 15.0.0\nUpdates `react` from 18.3.0 to 18.3.1",
				URL:         "https://example.test/pr/9",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/npm_and_yarn/group-frontend-deps",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "plan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "Planned order for 1 Dependabot pull request(s)") {
		t.Fatalf("plan output missing filtered plan header: %q", stdout)
	}
	if !strings.Contains(strings.Join(strings.Fields(stdout), " "), "1 #1 ci github-actions actions/cache patch") {
		t.Fatalf("plan output missing included PR: %q", stdout)
	}
	if !strings.Contains(stdout, "Excluded by filters (1):") {
		t.Fatalf("plan output missing excluded section: %q", stdout)
	}
	if !strings.Contains(stdout, "#9 Bump the npm_and_yarn group with 2 updates") {
		t.Fatalf("plan output missing excluded major PR: %q", stdout)
	}
}

func TestPlanCommandChangeKindAllIncludesAllPRs(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump actions/cache from 4.2.0 to 4.2.1",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/github_actions/actions/cache-4.2.1",
				BaseRefName: "main",
			},
			{
				Number:      9,
				Title:       "Bump the npm_and_yarn group with 2 updates",
				Body:        "Updates `next` from 14.2.0 to 15.0.0\nUpdates `react` from 18.3.0 to 18.3.1",
				URL:         "https://example.test/pr/9",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/npm_and_yarn/group-frontend-deps",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "plan", "--change-kind=all")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "Planned order for 2 Dependabot pull request(s)") {
		t.Fatalf("plan output missing full plan header: %q", stdout)
	}
	if !strings.Contains(strings.Join(strings.Fields(stdout), " "), "2 #9 major npm-and-yarn npm and yarn group major") {
		t.Fatalf("plan output missing included grouped major PR: %q", stdout)
	}
	if strings.Contains(stdout, "Excluded by filters") {
		t.Fatalf("plan output should not render excluded section with --change-kind=all: %q", stdout)
	}
}

func TestPlanCommandAllMajorShowsZeroPlanAndExcludedSection(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{{
			Number:      21,
			Title:       "Bump github.com/pkg/errors from 0.9.1 to 1.0.0",
			URL:         "https://example.test/pr/21",
			Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
			Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
			HeadRefName: "dependabot/go_modules/github.com/pkg/errors-1.0.0",
			BaseRefName: "main",
		}},
	}

	stdout, err := executeTestCommand(t, lister, "plan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "Planned order for 0 Dependabot pull request(s)") {
		t.Fatalf("plan output missing zero-plan header: %q", stdout)
	}
	if !strings.Contains(stdout, "Excluded by filters (1):") {
		t.Fatalf("plan output missing excluded section: %q", stdout)
	}
	if strings.Contains(stdout, noOpenDependabotPRsMessage) {
		t.Fatalf("plan output incorrectly reported no PRs: %q", stdout)
	}
}

func TestPlanCommandRejectsDetailsWithOutput(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{}
	_, err := executeTestCommand(t, lister, "plan", "--details", "--output", "-")
	if err == nil || !strings.Contains(err.Error(), "--details cannot be combined with --output") {
		t.Fatalf("error = %v, want conflicting flag error", err)
	}
	if len(lister.limits) != 0 {
		t.Fatal("conflicting output flags should be rejected before discovery")
	}
}

func TestScanCommandShowsGroupedDependencySummary(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      8,
				Title:       "Bump lodash from 4.17.20 to 4.17.21 in the frontend group",
				URL:         "https://example.test/pr/8",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/npm_and_yarn/packages-a599cde353",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "scan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "dependency: lodash (frontend group)") {
		t.Fatalf("scan output missing grouped dependency summary: %q", stdout)
	}
	if !strings.Contains(stdout, "classification: ecosystem=npm-and-yarn change=patch release=unknown grouped=yes type=unknown dev-tooling=no") {
		t.Fatalf("scan output missing grouped classification details: %q", stdout)
	}
	if strings.Contains(stdout, "dependency: packages-a599cde353") {
		t.Fatalf("scan output should not fall back to opaque grouped branch slug: %q", stdout)
	}
}

func TestScanCommandShowsMajorForGroupedBodyMajorBump(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      9,
				Title:       "Bump the npm_and_yarn group with 2 updates",
				Body:        "Updates `next` from 14.2.0 to 15.0.0\nUpdates `react` from 18.3.0 to 18.3.1",
				URL:         "https://example.test/pr/9",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/npm_and_yarn/group-frontend-deps",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "scan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	// This PR's title has no parseable "from X to Y" range (ChangeKind would otherwise report
	// "unknown"), but its body contains a major version bump. scan must report change=major here
	// since that's the same signal plan/execute use to bucket and exclude it as major by default.
	if !strings.Contains(stdout, "classification: ecosystem=npm-and-yarn change=major release=unknown grouped=yes type=unknown dev-tooling=no") {
		t.Fatalf("scan output should report change=major for a grouped PR with a major bump in its body: %q", stdout)
	}
}

func TestScanCommandNoResults(t *testing.T) {
	t.Parallel()

	stdout, err := executeTestCommand(t, &fakeLister{}, "scan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if strings.TrimSpace(stdout) != "No open Dependabot pull requests found." {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestScanCommandStillShowsMajorPRs(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{{
			Number:      11,
			Title:       "Bump github.com/pkg/errors from 0.9.1 to 1.0.0",
			URL:         "https://example.test/pr/11",
			Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
			Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
			HeadRefName: "dependabot/go_modules/github.com/pkg/errors-1.0.0",
			BaseRefName: "main",
		}},
	}

	stdout, err := executeTestCommand(t, lister, "scan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "#11 Bump github.com/pkg/errors from 0.9.1 to 1.0.0") {
		t.Fatalf("scan output missing major PR: %q", stdout)
	}
	if !strings.Contains(stdout, "classification: ecosystem=go-modules change=major release=unknown grouped=no type=unknown dev-tooling=no") {
		t.Fatalf("scan output missing major classification details: %q", stdout)
	}
}

func TestPlanCommandNoResults(t *testing.T) {
	t.Parallel()

	stdout, err := executeTestCommand(t, &fakeLister{}, "plan")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if strings.TrimSpace(stdout) != "No open Dependabot pull requests found." {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestScanCommandRejectsInvalidLimit(t *testing.T) {
	t.Parallel()

	_, err := executeTestCommand(t, &fakeLister{}, "--limit", "0", "scan")
	if err == nil {
		t.Fatal("Execute() error = nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "limit must be greater than zero") {
		t.Fatalf("error = %q", err)
	}
}

func TestDiscoveryErrorIncludesRepoHint(t *testing.T) {
	t.Parallel()

	_, err := executeTestCommand(t, &fakeLister{err: context.DeadlineExceeded}, "scan")
	if err == nil {
		t.Fatal("Execute() error = nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "rerun with --repo OWNER/REPO") {
		t.Fatalf("error = %q", err)
	}
}

func TestFormattingHelpers(t *testing.T) {
	t.Parallel()

	if got := displayOrUnknown(""); got != "unknown" {
		t.Fatalf("displayOrUnknown(\"\") = %q, want unknown", got)
	}
	if got := formatLabels(nil); got != "(none)" {
		t.Fatalf("formatLabels(nil) = %q, want (none)", got)
	}
}

func TestVerboseFlagParsing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		args      []string
		wantCount string
	}{
		{"no verbose flag", []string{"version"}, "0"},
		{"single -v", []string{"-v", "version"}, "1"},
		{"double -vv", []string{"-vv", "version"}, "2"},
		{"triple -vvv", []string{"-vvv", "version"}, "3"},
		{"long form once", []string{"--verbose", "version"}, "1"},
		{"long form twice", []string{"--verbose", "--verbose", "version"}, "2"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cmd := newRootCommand(commandDeps{lister: &fakeLister{}})
			cmd.SetArgs(tc.args)
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})

			if err := cmd.Execute(); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}

			got := cmd.PersistentFlags().Lookup("verbose").Value.String()
			if got != tc.wantCount {
				t.Errorf("verbose count = %q, want %q", got, tc.wantCount)
			}
		})
	}
}

// pflag turns the first backticked phrase of a flag's usage into its value placeholder, so a
// quoted command such as `depflow plan -o` would render as "--plan depflow plan -o".
func TestFlagPlaceholdersAreSingleWords(t *testing.T) {
	t.Parallel()

	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		check := func(flag *pflag.Flag) {
			if placeholder, _ := pflag.UnquoteUsage(flag); strings.ContainsAny(placeholder, " \t") {
				t.Errorf("%s --%s placeholder = %q, want a single word", cmd.CommandPath(), flag.Name, placeholder)
			}
		}
		cmd.LocalFlags().VisitAll(check)
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(newRootCommand(commandDeps{}))
}

func TestHelpShowsFilePlaceholders(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		args []string
		want string
	}{
		{args: []string{"plan", "--help"}, want: "-o, --output FILE"},
		{args: []string{"execute", "--help"}, want: "--plan FILE"},
	} {
		run := runWithDeps(t, commandDeps{}, "", test.args...)
		if run.err != nil {
			t.Fatalf("%v: Execute() error = %v", test.args, run.err)
		}
		if !strings.Contains(run.stdout, test.want) {
			t.Fatalf("%v: help missing %q:\n%s", test.args, test.want, run.stdout)
		}
	}
}

func TestCommandsRejectPositionalArguments(t *testing.T) {
	t.Parallel()

	for _, command := range []string{"scan", "plan", "execute", "version"} {
		lister := &fakeLister{}
		_, err := executeTestCommand(t, lister, "--repo", "owner/repo", command, "extra-arg")
		if err == nil || !strings.Contains(err.Error(), `unknown command "extra-arg"`) {
			t.Fatalf("%s extra-arg: error = %v, want unknown command error", command, err)
		}
		if len(lister.limits) != 0 {
			t.Fatalf("%s extra-arg: discovery ran before argument validation", command)
		}
	}
}

func TestRepoHintOmittedForAuthFailures(t *testing.T) {
	t.Parallel()

	authErr := fmt.Errorf("running gh pr list: %w", githubcli.ErrAuthRequired)
	tests := []struct {
		name     string
		deps     commandDeps
		args     []string
		wantHint bool
	}{
		{name: "discovery auth failure", deps: commandDeps{lister: &fakeLister{err: authErr}}, args: []string{"plan"}},
		{name: "discovery other failure", deps: commandDeps{lister: &fakeLister{err: errors.New("not a git repository")}}, args: []string{"plan"}, wantHint: true},
		{name: "repo resolution auth failure", deps: commandDeps{lister: planFileFixture(), resolver: &fakeRepoResolver{err: authErr}}, args: []string{"plan", "-o", "-"}},
		{name: "repo resolution other failure", deps: commandDeps{lister: planFileFixture(), resolver: &fakeRepoResolver{err: errors.New("no git remotes")}}, args: []string{"plan", "-o", "-"}, wantHint: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			run := runWithDeps(t, test.deps, "", test.args...)
			if run.err == nil {
				t.Fatal("Execute() error = nil, want non-nil")
			}
			if got := strings.Contains(run.err.Error(), rerunWithRepoFlagHint); got != test.wantHint {
				t.Fatalf("error = %q, hint present = %v, want %v", run.err, got, test.wantHint)
			}
		})
	}
}

// cancellingResolver cancels the run while gh repo view runs and fails with an error that does not
// name the cancellation, so only the run's context says the run was cancelled.
type cancellingResolver struct {
	cancel context.CancelFunc
}

func (r cancellingResolver) ResolveRepo(context.Context) (repo.Repository, error) {
	r.cancel()
	return repo.Repository{}, errors.New("resolving repository: signal: killed")
}

func TestCancelledRepoResolutionOmitsTheRepoHint(t *testing.T) {
	t.Parallel()

	plan := writeTestPlan(t, "repo github.com/owner/repo", "pick #10")
	tests := []struct {
		name string
		args []string
	}{
		{name: "execute --plan", args: []string{"execute", "--plan", plan}},
		{name: "execute --dry-run", args: []string{"execute", "--dry-run"}},
		{name: "plan -o", args: []string{"plan", "-o", "-"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cmd := newRootCommand(commandDeps{lister: planFileFixture(), resolver: cancellingResolver{cancel: cancel}})
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs(test.args)
			err := cmd.ExecuteContext(ctx)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
			if strings.Contains(err.Error(), "--repo") {
				t.Fatalf("error = %q, want no --repo hint for a cancelled run", err)
			}
		})
	}
}
