package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/executor"
	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

type fakeRepoResolver struct {
	repo  string
	err   error
	calls int
}

// ResolveRepo returns repo on github.com unless it names a host, as gh reports a host-qualified
// repository.
func (f *fakeRepoResolver) ResolveRepo(_ context.Context) (repo.Repository, error) {
	f.calls++
	if f.err != nil {
		return repo.Repository{}, f.err
	}

	return repo.Parse(f.repo, repo.DefaultHost)
}

// fakeGitHub returns an in-memory GitHub holding lister's PRs, first commits included, as open,
// mergeable and up to date with passing checks, where merging into main starts post-merge CI that
// passes.
func fakeGitHub(lister *fakeLister) *githubtest.GitHub {
	fake := githubtest.New()
	for _, pr := range lister.pullRequests {
		var labels []string
		for _, label := range pr.Labels {
			labels = append(labels, label.Name)
		}
		fake.AddPR(githubtest.PR{
			Number:             pr.Number,
			Title:              pr.Title,
			Body:               pr.Body,
			URL:                pr.URL,
			Author:             pr.Author.Login,
			Labels:             labels,
			Draft:              pr.IsDraft,
			FirstCommitMessage: lister.commitMessages[pr.Number],
			HeadRefName:        pr.HeadRefName,
			BaseRefName:        pr.BaseRefName,
			Checks:             []githubtest.Check{{Name: "ci", Conclusion: "success"}},
		})
	}
	fake.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "success"})
	return fake
}

// failCI gives PR number a new head commit whose ci check fails.
func failCI(fake *githubtest.GitHub, number int) {
	fake.Push(number, fmt.Sprintf("pr-%d-failing", number), []githubtest.Check{{Name: "ci", Conclusion: "failure"}})
}

// callRepos lists the repository of each call fake received for ops.
func callRepos(fake *githubtest.GitHub, ops ...githubtest.Op) []string {
	var repos []string
	for _, call := range fake.Calls(ops...) {
		repos = append(repos, call.Repo.String())
	}
	return repos
}

func TestExecuteCommandResolvesRepoBeforeExecutorRun(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{{
			Number:      42,
			Title:       "Bump lodash from 4.17.20 to 4.17.21",
			URL:         "https://example.test/pr/42",
			Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
			Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
			HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
			BaseRefName: "main",
		}},
	}
	operator := fakeGitHub(lister)
	resolver := &fakeRepoResolver{repo: "owner/repo"}

	cmd := newRootCommand(commandDeps{lister: lister, operator: operator, resolver: resolver})
	cmd.SetArgs([]string{"execute"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if lister.repo != "" {
		t.Fatalf("lister repo = %q, want empty repo so gh can infer it during discovery", lister.repo)
	}
	if resolver.calls != 1 {
		t.Fatalf("ResolveRepo() calls = %d, want 1", resolver.calls)
	}
	for _, op := range []githubtest.Op{githubtest.OpView, githubtest.OpCompare, githubtest.OpApprove, githubtest.OpMerge} {
		assertAllReposEqual(t, callRepos(operator, op), "github.com/owner/repo")
	}
}

func TestExecuteCommandFailsWhenRepoCannotBeResolved(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{{
			Number:      42,
			Title:       "Bump lodash from 4.17.20 to 4.17.21",
			URL:         "https://example.test/pr/42",
			Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
			Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
			HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
			BaseRefName: "main",
		}},
	}
	operator := fakeGitHub(lister)
	resolver := &fakeRepoResolver{err: errors.New("not in a git repository")}

	cmd := newRootCommand(commandDeps{lister: lister, operator: operator, resolver: resolver})
	cmd.SetArgs([]string{"execute"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("Execute() error = nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "resolving current repository") {
		t.Fatalf("error = %q, want repo resolution context", err)
	}
	if !strings.Contains(err.Error(), "--repo OWNER/REPO") {
		t.Fatalf("error = %q, want --repo hint", err)
	}
	if calls := operator.Calls(githubtest.OpView, githubtest.OpCompare, githubtest.OpApprove, githubtest.OpMerge); len(calls) != 0 {
		t.Fatalf("executor was called before repo resolution succeeded: %v", calls)
	}
}

func TestExecuteCommandRejectsNonPositiveDurations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		flag  string
		value string
	}{
		{name: "poll interval zero", flag: "--poll-interval", value: "0s"},
		{name: "check timeout negative", flag: "--check-timeout", value: "-1s"},
		{name: "post merge delay zero", flag: "--post-merge-delay", value: "0s"},
		{name: "post merge timeout negative", flag: "--post-merge-timeout", value: "-1s"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			lister := &fakeLister{}
			cmd := newRootCommand(commandDeps{lister: lister})
			cmd.SetArgs([]string{"execute", tc.flag, tc.value})
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})

			err := cmd.Execute()
			if err == nil {
				t.Fatal("Execute() error = nil, want non-nil")
			}

			want := "flag " + tc.flag + " must be greater than zero"
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %q, want %q", err, want)
			}
			if len(lister.limits) != 0 {
				t.Fatalf("ListOpenPullRequests() should not be called for invalid durations, got limits %v", lister.limits)
			}
		})
	}
}

func TestExecuteCommandRejectsInvalidPollingRelationships(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "poll interval below minimum",
			args: []string{"execute", "--poll-interval", "4s"},
			want: "flag --poll-interval must be at least 5s",
		},
		{
			name: "check timeout must exceed poll interval",
			args: []string{"execute", "--poll-interval", "5s", "--check-timeout", "5s"},
			want: "flag --check-timeout must be greater than --poll-interval",
		},
		{
			name: "post merge timeout must exceed poll interval",
			args: []string{"execute", "--poll-interval", "5s", "--post-merge-timeout", "5s"},
			want: "flag --post-merge-timeout must be greater than --poll-interval",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			lister := &fakeLister{}
			cmd := newRootCommand(commandDeps{lister: lister})
			cmd.SetArgs(tc.args)
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})

			err := cmd.Execute()
			if err == nil {
				t.Fatal("Execute() error = nil, want non-nil")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want %q", err, tc.want)
			}
			if len(lister.limits) != 0 {
				t.Fatalf("ListOpenPullRequests() should not be called for invalid polling options, got limits %v", lister.limits)
			}
		})
	}
}

func TestExecuteCommandDryRunPrintsPlanWithoutResolvingRepoOrExecuting(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{{
			Number:      42,
			Title:       "Bump lodash from 4.17.20 to 4.17.21",
			URL:         "https://example.test/pr/42",
			Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
			Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
			HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
			BaseRefName: "main",
		}},
	}
	operator := fakeGitHub(lister)
	resolver := &fakeRepoResolver{repo: "owner/repo"}

	cmd := newRootCommand(commandDeps{lister: lister, operator: operator, resolver: resolver})
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd.SetArgs([]string{"execute", "--dry-run"})
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout.String(), "Dry run: 1 PR(s) would be processed in this order:") {
		t.Fatalf("stdout = %q, want dry-run header", stdout.String())
	}
	if !strings.Contains(stdout.String(), "1. #42 [patch] Bump lodash from 4.17.20 to 4.17.21") {
		t.Fatalf("stdout = %q, want planned PR entry", stdout.String())
	}
	if strings.Contains(stdout.String(), "Excluded by filters") {
		t.Fatalf("stdout = %q, should not render exclusion notice when no major PRs exist", stdout.String())
	}
	if resolver.calls != 1 {
		t.Fatalf("ResolveRepo() calls = %d, want 1 for dry-run policy lookup", resolver.calls)
	}
	if calls := operator.Calls(githubtest.OpView, githubtest.OpCompare, githubtest.OpApprove, githubtest.OpMerge); len(calls) != 0 {
		t.Fatalf("executor should not run in dry-run mode: %v", calls)
	}
}

func TestExecuteCommandAdminFlagPassesAdminOverrideToMerge(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{{
			Number:      42,
			Title:       "Bump lodash from 4.17.20 to 4.17.21",
			URL:         "https://example.test/pr/42",
			Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
			Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
			HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
			BaseRefName: "main",
		}},
	}
	operator := fakeGitHub(lister)
	failCI(operator, 42)

	cmd := newRootCommand(commandDeps{
		lister:   lister,
		operator: operator,
		resolver: &fakeRepoResolver{repo: "owner/repo"},
	})
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd.SetArgs([]string{"execute", "--admin"})
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if merges := operator.Calls(githubtest.OpMerge); len(merges) != 1 || !merges[0].Admin {
		t.Fatalf("merge calls = %+v, want one admin merge", merges)
	}
	if !strings.Contains(stdout.String(), "#42 Bump lodash from 4.17.20 to 4.17.21 — merged") {
		t.Fatalf("stdout = %q, want merged execution summary", stdout.String())
	}
}

// TestExecuteVerbosity runs one admin merge past a failed check with stderr redirected, where no
// progress bar is drawn and every line has to reach stderr by itself.
func TestExecuteVerbosity(t *testing.T) {
	t.Parallel()

	const (
		warning = "⚠️ Warning: merging #13 despite failed checks: ci\n"
		step    = "  #13: merged\n"
	)
	records := []string{
		`level=WARN msg="admin override: continuing despite failed CI checks" pr=13 failed_checks=1`,
		`level=WARN msg="admin override: bypassed failed check" pr=13 check=ci conclusion=failure`,
		`level=INFO msg="PR merged" number=13`,
		`level=DEBUG msg="checks still pending, waiting" number=13`,
	}
	log := []string{"level="}
	text := []string{warning, step}
	tests := []struct {
		name      string
		verbosity []string
		want      []string
		hidden    []string
	}{
		{name: "default", want: []string{warning}, hidden: append(log, step)},
		{name: "-v", verbosity: []string{"-v"}, want: text, hidden: log},
		{name: "-vv", verbosity: []string{"-vv"}, want: records, hidden: text},
		{name: "-vvv", verbosity: []string{"-vvv"}, want: records, hidden: text},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				// #13 is first in the plan. Its check is pending at the first look, then fails.
				operator := fakeGitHub(planFileFixture())
				operator.Push(13, "pr-13-failing", []githubtest.Check{{Name: "ci", Conclusion: "failure", After: time.Second}})
				args := append(test.verbosity, "--repo", "owner/repo", "--limit", "1", "execute", "--admin")
				run := runWithDeps(t, commandDeps{lister: planFileFixture(), operator: operator}, "", args...)
				if run.err != nil {
					t.Fatalf("Execute() error = %v\n%s", run.err, run.stdout)
				}
				for _, text := range test.want {
					if strings.Count(run.stderr, text) != 1 {
						t.Errorf("stderr should contain %q once:\n%s", text, run.stderr)
					}
				}
				for _, text := range test.hidden {
					if strings.Contains(run.stderr, text) {
						t.Errorf("stderr should not contain %q:\n%s", text, run.stderr)
					}
				}
			})
		})
	}
}

func TestExecuteCommandExcludesMajorUpdatesByDefault(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump lodash from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
				BaseRefName: "main",
			},
			{
				Number:      2,
				Title:       "Bump github.com/pkg/errors from 0.9.1 to 1.0.0",
				URL:         "https://example.test/pr/2",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/go_modules/github.com/pkg/errors-1.0.0",
				BaseRefName: "main",
			},
		},
	}
	operator := fakeGitHub(lister)
	resolver := &fakeRepoResolver{repo: "owner/repo"}

	cmd := newRootCommand(commandDeps{lister: lister, operator: operator, resolver: resolver})
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd.SetArgs([]string{"execute"})
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout.String(), "Excluded by filters (1):") {
		t.Fatalf("stdout = %q, want exclusion notice", stdout.String())
	}
	if !strings.Contains(stdout.String(), "#2 Bump github.com/pkg/errors from 0.9.1 to 1.0.0") {
		t.Fatalf("stdout = %q, want excluded major PR", stdout.String())
	}
	if resolver.calls != 1 {
		t.Fatalf("ResolveRepo() calls = %d, want 1", resolver.calls)
	}
	if got := fmt.Sprint(operator.Calls(githubtest.OpApprove, githubtest.OpMerge)); got != "[approve #1 merge #1]" {
		t.Fatalf("executor should process only the non-major PR: approvals and merges = %s", got)
	}
}

func TestExecuteCommandAllMajorIsNoOp(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{{
			Number:      2,
			Title:       "Bump github.com/pkg/errors from 0.9.1 to 1.0.0",
			URL:         "https://example.test/pr/2",
			Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
			Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
			HeadRefName: "dependabot/go_modules/github.com/pkg/errors-1.0.0",
			BaseRefName: "main",
		}},
	}
	operator := fakeGitHub(lister)
	resolver := &fakeRepoResolver{repo: "owner/repo"}

	cmd := newRootCommand(commandDeps{lister: lister, operator: operator, resolver: resolver})
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd.SetArgs([]string{"execute"})
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout.String(), "Excluded by filters (1):") {
		t.Fatalf("stdout = %q, want exclusion notice", stdout.String())
	}
	if !strings.Contains(stdout.String(), noEligiblePRsMessage) {
		t.Fatalf("stdout = %q, want no-op message", stdout.String())
	}
	if resolver.calls != 0 {
		t.Fatalf("ResolveRepo() calls = %d, want 0", resolver.calls)
	}
	if calls := operator.Calls(githubtest.OpView, githubtest.OpCompare, githubtest.OpApprove, githubtest.OpMerge); len(calls) != 0 {
		t.Fatalf("executor should not run for all-major no-op: %v", calls)
	}
}

func TestExecuteCommandDryRunWithExclusions(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump lodash from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
				BaseRefName: "main",
			},
			{
				Number:      2,
				Title:       "Bump github.com/pkg/errors from 0.9.1 to 1.0.0",
				URL:         "https://example.test/pr/2",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/go_modules/github.com/pkg/errors-1.0.0",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "execute", "--dry-run")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(stdout, "Excluded by filters (1):") {
		t.Fatalf("stdout = %q, want exclusion notice", stdout)
	}
	if !strings.Contains(stdout, "Dry run: 1 PR(s) would be processed in this order:") {
		t.Fatalf("stdout = %q, want filtered dry-run header", stdout)
	}
	if !strings.Contains(stdout, "1. #1 [patch] Bump lodash from 4.17.20 to 4.17.21") {
		t.Fatalf("stdout = %q, want non-major dry-run item", stdout)
	}
}

func TestExecuteCommandChangeKindAllIncludesAllPRs(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump lodash from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
				BaseRefName: "main",
			},
			{
				Number:      2,
				Title:       "Bump github.com/pkg/errors from 0.9.1 to 1.0.0",
				URL:         "https://example.test/pr/2",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/go_modules/github.com/pkg/errors-1.0.0",
				BaseRefName: "main",
			},
		},
	}

	stdout, err := executeTestCommand(t, lister, "execute", "--dry-run", "--change-kind=all")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if strings.Contains(stdout, "Excluded by filters") {
		t.Fatalf("stdout = %q, should not exclude majors with --change-kind=all", stdout)
	}
	if !strings.Contains(stdout, "Dry run: 2 PR(s) would be processed in this order:") {
		t.Fatalf("stdout = %q, want full dry-run header", stdout)
	}
	if !strings.Contains(stdout, "2. #2 [major] Bump github.com/pkg/errors from 0.9.1 to 1.0.0") {
		t.Fatalf("stdout = %q, want included major dry-run item", stdout)
	}
}

func TestExecuteCommandPropagatesExecutorFailure(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{{
			Number:      42,
			Title:       "Bump lodash from 4.17.20 to 4.17.21",
			URL:         "https://example.test/pr/42",
			Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
			Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
			HeadRefName: "dependabot/npm_and_yarn/lodash-4.17.21",
			BaseRefName: "main",
		}},
	}
	operator := fakeGitHub(lister)
	failCI(operator, 42)

	cmd := newRootCommand(commandDeps{
		lister:   lister,
		operator: operator,
		resolver: &fakeRepoResolver{repo: "owner/repo"},
	})
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd.SetArgs([]string{"execute"})
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	err := cmd.Execute()
	if err == nil {
		t.Fatal("Execute() error = nil, want non-nil")
	}
	if !errors.Is(err, executor.ErrExecutionFailed) {
		t.Fatalf("error = %v, want ErrExecutionFailed", err)
	}
	if merges := operator.Calls(githubtest.OpMerge); len(merges) != 0 {
		t.Fatalf("merge calls = %v, want no merge attempts after executor failure", merges)
	}
	if !strings.Contains(stdout.String(), "Execution Summary") {
		t.Fatalf("stdout = %q, want execution summary", stdout.String())
	}
	if !strings.Contains(stdout.String(), "#42 Bump lodash from 4.17.20 to 4.17.21") || !strings.Contains(stdout.String(), "failed") {
		t.Fatalf("stdout = %q, want failed PR summary", stdout.String())
	}
}

func TestExecuteCommandReportsPostMergeFailure(t *testing.T) {
	t.Parallel()

	lister := &fakeLister{
		pullRequests: []githubcli.PullRequest{
			{
				Number:      1,
				Title:       "Bump alpha from 4.17.20 to 4.17.21",
				URL:         "https://example.test/pr/1",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/npm_and_yarn/alpha-4.17.21",
				BaseRefName: "main",
			},
			{
				Number:      2,
				Title:       "Bump zeta from 5.0.0 to 5.0.1",
				URL:         "https://example.test/pr/2",
				Author:      githubcli.PullRequestAuthor{Login: "dependabot[bot]"},
				Labels:      []githubcli.PullRequestLabel{{Name: "dependencies"}},
				HeadRefName: "dependabot/npm_and_yarn/zeta-5.0.1",
				BaseRefName: "main",
			},
		},
	}
	operator := fakeGitHub(lister)
	operator.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "failure"})

	cmd := newRootCommand(commandDeps{
		lister:   lister,
		operator: operator,
		resolver: &fakeRepoResolver{repo: "owner/repo"},
	})
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd.SetArgs([]string{"execute", "--post-merge-delay", "1ms"})
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	err := cmd.Execute()
	if err == nil {
		t.Fatal("Execute() error = nil, want non-nil")
	}
	if !errors.Is(err, executor.ErrExecutionFailed) {
		t.Fatalf("error = %v, want ErrExecutionFailed", err)
	}
	if !strings.Contains(stdout.String(), "#1 Bump alpha from 4.17.20 to 4.17.21 — merged, post-merge CI failed (") {
		t.Fatalf("stdout = %q, want the PR reported as merged, post-merge CI failed", stdout.String())
	}
	if !strings.Contains(stdout.String(), "\nMerged: 0\nMerged, post-merge CI failed: #1\n") || strings.Contains(stdout.String(), "Failed:") {
		t.Fatalf("stdout = %q, want the PR in its own totals line, not among the failed PRs", stdout.String())
	}
	if merges := operator.Calls(githubtest.OpMerge); len(merges) != 1 {
		t.Fatalf("merge calls = %v, want one merge attempt", merges)
	}
}

func assertAllReposEqual(t *testing.T, got []string, want string) {
	t.Helper()

	if len(got) == 0 {
		t.Fatalf("repo list = %v, want at least one call with %q", got, want)
	}

	for _, repo := range got {
		if repo != want {
			t.Fatalf("repo = %q, want %q across all calls (%v)", repo, want, got)
		}
	}
}
