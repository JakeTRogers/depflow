package githubtest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JakeTRogers/depflow/internal/githubcli"
	"github.com/JakeTRogers/depflow/internal/merge"
	"github.com/JakeTRogers/depflow/internal/repo"
)

var repository = repo.MustParse("owner/repo", repo.DefaultHost)

var (
	mergeMethod  = merge.MustParseMethod("merge")
	squashMethod = merge.MustParseMethod("squash")
)

func TestViewPullRequestReportsDefaultsAndTimedChecks(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := New()
		fake.AddPR(PR{Number: 7, Title: "Bump foo", Checks: []Check{
			{Name: "build", Conclusion: "success"},
			{Context: "ci/status", Conclusion: "failure", After: time.Minute},
			{Name: "never", Conclusion: ""},
		}})

		want := githubcli.PRDetail{
			Number:      7,
			Title:       "Bump foo",
			State:       "OPEN",
			Mergeable:   "MERGEABLE",
			HeadRefName: "dependabot/pr-7",
			HeadRefOid:  "pr-7-head",
			BaseRefName: "main",
			StatusCheckRollup: []githubcli.StatusCheck{
				{Name: "build", Status: "completed", Conclusion: "success"},
				{Context: "ci/status", Status: "in_progress"},
				{Name: "never", Status: "in_progress"},
			},
		}
		got, err := fake.ViewPullRequest(t.Context(), repository, 7)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("ViewPullRequest() = %+v, %v; want %+v", got, err, want)
		}

		time.Sleep(time.Minute)
		want.StatusCheckRollup[1] = githubcli.StatusCheck{Context: "ci/status", Status: "completed", Conclusion: "failure"}
		if got, _ := fake.ViewPullRequest(t.Context(), repository, 7); !reflect.DeepEqual(got.StatusCheckRollup, want.StatusCheckRollup) {
			t.Fatalf("checks after a minute = %+v, want %+v", got.StatusCheckRollup, want.StatusCheckRollup)
		}

		if _, err := fake.ViewPullRequest(t.Context(), repository, 8); err == nil {
			t.Fatal("ViewPullRequest() of an unknown PR succeeded, want error")
		}
		if got := fake.Calls(OpView); !reflect.DeepEqual(got, []Call{{Op: OpView, Repo: repository, Number: 7}, {Op: OpView, Repo: repository, Number: 7}, {Op: OpView, Repo: repository, Number: 8}}) {
			t.Fatalf("Calls(OpView) = %+v", got)
		}
	})
}

func TestCallsOnCancelledContextFailWithContextError(t *testing.T) {
	t.Parallel()

	fake := New()
	fake.AddPR(PR{Number: 1})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := fake.ViewPullRequest(ctx, repository, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("ViewPullRequest() error = %v, want %v", err, context.Canceled)
	}
}

func TestBranchesFallBehindAndRebaseOnRequest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		fake := New()
		fake.AddPR(PR{Number: 1, BehindBy: 2, Checks: []Check{{Name: "ci", Conclusion: "success", After: time.Minute}}})
		fake.AddPR(PR{Number: 2, BaseRefName: "release"})
		fake.AddPR(PR{Number: 3, State: "MERGED"})

		behind := func(number int, base string) int {
			t.Helper()
			comparison, err := fake.CompareBranches(ctx, repository, base, fmt.Sprintf("dependabot/pr-%d", number))
			if err != nil {
				t.Fatalf("CompareBranches(#%d) error = %v", number, err)
			}
			return comparison.BehindBy
		}

		fake.AdvanceBase("main")
		if got := []int{behind(1, "main"), behind(2, "release")}; !reflect.DeepEqual(got, []int{3, 0}) {
			t.Fatalf("behind after main advanced = %v, want [3 0]", got)
		}
		if _, err := fake.CompareBranches(ctx, repository, "main", "dependabot/pr-3"); err == nil {
			t.Fatal("CompareBranches() of a merged PR's deleted branch succeeded, want error")
		}

		time.Sleep(time.Minute)
		if err := fake.CommentOnPR(ctx, repository, 1, "thanks"); err != nil || behind(1, "main") != 3 {
			t.Fatalf("an ordinary comment rebased the PR: err = %v", err)
		}
		if err := fake.CommentOnPR(ctx, repository, 1, "@dependabot rebase"); err != nil {
			t.Fatalf("CommentOnPR() error = %v", err)
		}
		detail, _ := fake.ViewPullRequest(ctx, repository, 1)
		if behind(1, "main") != 0 || detail.HeadRefOid != "pr-1-head-rebased" || detail.StatusCheckRollup[0].Status != "in_progress" {
			t.Fatalf("after rebase: behind = %d, detail = %+v; want up to date on a new head with checks rerunning", behind(1, "main"), detail)
		}

		fake.Push(1, "sha-pushed", []Check{{Name: "lint", Conclusion: "success"}})
		fake.DependabotRebase(2)
		detail, _ = fake.ViewPullRequest(ctx, repository, 1)
		want := []githubcli.StatusCheck{{Name: "lint", Status: "completed", Conclusion: "success"}}
		if detail.HeadRefOid != "sha-pushed" || !reflect.DeepEqual(detail.StatusCheckRollup, want) {
			t.Fatalf("after push: %+v", detail)
		}
		if got := fake.Calls(OpComment); len(got) != 2 || got[1].Body != "@dependabot rebase" || got[1].Number != 1 {
			t.Fatalf("Calls(OpComment) = %+v", got)
		}
		if got := fake.Calls(OpCompare)[0]; got.Base != "main" || got.Branch != "dependabot/pr-1" {
			t.Fatalf("first compare call = %+v", got)
		}
	})
}

func TestUnknownPRPanicsInSetup(t *testing.T) {
	t.Parallel()

	defer func() {
		if recover() == nil {
			t.Fatal("DependabotRebase() of an unknown PR did not panic")
		}
	}()
	New().DependabotRebase(9)
}

func TestMergeStartsPostMergeCIOnItsBase(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		fake := New()
		fake.AddPR(PR{Number: 1})
		fake.AddPR(PR{Number: 2})
		fake.AddRun("main", Run{Name: "Nightly", Event: "schedule", HeadSHA: "older", Conclusion: "success"})
		fake.SetPostMergeCI("main", Run{Name: "CI", Conclusion: "failure", After: time.Minute}, Run{Name: "Docs"})

		if err := fake.MergePullRequest(ctx, repository, 2, false, mergeMethod, "stale-head"); err == nil {
			t.Fatal("MergePullRequest() pinned to a stale head succeeded, want error")
		}
		if err := fake.ApprovePullRequest(ctx, repository, 1); err != nil {
			t.Fatalf("ApprovePullRequest() error = %v", err)
		}
		if err := fake.MergePullRequest(ctx, repository, 1, true, squashMethod, "pr-1-head"); err != nil {
			t.Fatalf("MergePullRequest() error = %v", err)
		}
		if err := fake.MergePullRequest(ctx, repository, 1, false, squashMethod, ""); err == nil {
			t.Fatal("merging a merged PR succeeded, want error")
		}

		detail, _ := fake.ViewPullRequest(ctx, repository, 1)
		if detail.State != "MERGED" || detail.MergeCommit.OID != "pr-1-merge" {
			t.Fatalf("merged PR = %+v, want MERGED with merge commit pr-1-merge", detail)
		}
		wantRuns := []githubcli.WorkflowRun{
			{Name: "Nightly", Event: "schedule", HeadSHA: "older", Status: "completed", Conclusion: "success"},
			{Name: "CI", Event: "push", HeadSHA: "pr-1-merge", Status: "in_progress"},
			{Name: "Docs", Event: "push", HeadSHA: "pr-1-merge", Status: "in_progress"},
		}
		if runs, err := fake.ListWorkflowRuns(ctx, repository, "main"); err != nil || !reflect.DeepEqual(runs, wantRuns) {
			t.Fatalf("ListWorkflowRuns() = %+v, %v; want %+v", runs, err, wantRuns)
		}
		time.Sleep(time.Minute)
		wantRuns[1].Status, wantRuns[1].Conclusion = "completed", "failure"
		if runs, _ := fake.ListWorkflowRuns(ctx, repository, "main"); !reflect.DeepEqual(runs, wantRuns) {
			t.Fatalf("runs after a minute = %+v, want %+v", runs, wantRuns)
		}

		if got := fmt.Sprint(fake.Calls(OpApprove, OpMerge)); got != "[merge #2 approve #1 merge #1 merge #1]" {
			t.Fatalf("approve and merge calls = %s", got)
		}
		if call := fake.Calls(OpMerge)[1]; !call.Admin || call.Method != squashMethod || call.HeadSHA != "pr-1-head" {
			t.Fatalf("merge call = %+v, want admin squash pinned to pr-1-head", call)
		}
		if got := fmt.Sprint(fake.Calls(OpListRuns)); got != "[list-runs main list-runs main]" {
			t.Fatalf("list calls = %s", got)
		}
		if err := fake.ApprovePullRequest(ctx, repository, 9); err == nil {
			t.Fatal("ApprovePullRequest() of an unknown PR succeeded, want error")
		}
	})
}

func TestFailuresAndMergePolicy(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	fake := New()
	fake.AddPR(PR{Number: 42})
	disabled := errors.New("method disabled")
	offline := errors.New("offline")

	if err := fake.CheckMergeAllowed(ctx, repository, 42, squashMethod); err != nil {
		t.Fatalf("CheckMergeAllowed() error = %v, want nil by default", err)
	}
	ghes := repo.MustParse("host.example/owner/repo", "")
	caps, err := fake.ReadMergeCapabilities(ctx, ghes)
	if want := (githubcli.MergeCapabilities{Repo: ghes, Methods: merge.Methods()}); err != nil || !reflect.DeepEqual(caps, want) {
		t.Fatalf("ReadMergeCapabilities() = %+v, %v; want %+v", caps, err, want)
	}

	fake.Fail(OpCheckMergeAllowed, 43, disabled)
	fake.Fail(OpView, 0, offline)
	fake.SetCapabilities(githubcli.MergeCapabilities{Repo: repository, Methods: []merge.Method{squashMethod}})
	if err := fake.CheckMergeAllowed(ctx, repository, 42, mergeMethod); err != nil {
		t.Fatalf("CheckMergeAllowed(#42) error = %v, want nil", err)
	}
	if err := fake.CheckMergeAllowed(ctx, repository, 43, mergeMethod); !errors.Is(err, disabled) {
		t.Fatalf("CheckMergeAllowed(#43) error = %v, want %v", err, disabled)
	}
	if _, err := fake.ViewPullRequest(ctx, repository, 42); !errors.Is(err, offline) {
		t.Fatalf("ViewPullRequest() error = %v, want %v", err, offline)
	}
	if caps, _ := fake.ReadMergeCapabilities(ctx, repository); !caps.Repo.Same(repository) || len(caps.Methods) != 1 {
		t.Fatalf("ReadMergeCapabilities() = %+v, want the capabilities set", caps)
	}

	fake.Fail(OpView, 0, nil)
	fake.Fail(OpReadCapabilities, 0, offline)
	if _, err := fake.ViewPullRequest(ctx, repository, 42); err != nil {
		t.Fatalf("ViewPullRequest() error = %v after clearing the failure", err)
	}
	if _, err := fake.ReadMergeCapabilities(ctx, repository); !errors.Is(err, offline) {
		t.Fatalf("ReadMergeCapabilities() error = %v, want %v", err, offline)
	}
	if got := fmt.Sprint(fake.Calls(OpCheckMergeAllowed, OpReadCapabilities)); got != "[check-merge-allowed #42 read-capabilities check-merge-allowed #42 check-merge-allowed #43 read-capabilities read-capabilities]" {
		t.Fatalf("policy calls = %s", got)
	}
	if got := fake.Calls(OpCheckMergeAllowed)[1].Method; got != mergeMethod {
		t.Fatalf("policy call method = %q, want merge", got)
	}
}

func TestHangBlocksUntilTheContextIsDone(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := New()
		fake.Hang(OpReadCapabilities)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		start := time.Now()
		if _, err := fake.ReadMergeCapabilities(ctx, repository); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != time.Second {
			t.Fatalf("ReadMergeCapabilities() error = %v after %s, want deadline exceeded after 1s", err, time.Since(start))
		}
	})
}

func TestAfterChangesStateBeforeTheFirstCallDue(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		fake := New()
		fake.AddPR(PR{Number: 1, Checks: []Check{{Name: "ci", Conclusion: "success"}}})
		fake.After(2*time.Second, func() { fake.Push(1, "second", nil) })
		fake.After(time.Second, func() {
			if err := fake.CommentOnPR(ctx, repository, 1, "@dependabot rebase"); err != nil {
				t.Errorf("CommentOnPR() inside After error = %v", err)
			}
		})
		var seen []string
		fake.OnView(func(detail githubcli.PRDetail) { seen = append(seen, detail.HeadRefOid) })

		view := func() {
			t.Helper()
			if _, err := fake.ViewPullRequest(ctx, repository, 1); err != nil {
				t.Fatalf("ViewPullRequest() error = %v", err)
			}
		}
		view()
		time.Sleep(time.Second - time.Nanosecond)
		view()
		time.Sleep(time.Nanosecond)
		view()
		time.Sleep(time.Hour)
		view()

		if want := []string{"pr-1-head", "pr-1-head", "pr-1-head-rebased", "second"}; !reflect.DeepEqual(seen, want) {
			t.Fatalf("heads seen = %v, want %v", seen, want)
		}
	})
}

func TestClosedPRIsNoLongerOpen(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	fake := New()
	fake.AddPR(PR{Number: 7})
	fake.Close(7)

	if detail, err := fake.ViewPullRequest(ctx, repository, 7); err != nil || detail.State != "CLOSED" {
		t.Fatalf("ViewPullRequest() = %+v, %v; want a closed PR", detail, err)
	}
	if err := fake.MergePullRequest(ctx, repository, 7, false, mergeMethod, ""); err == nil {
		t.Fatal("MergePullRequest() error = nil, want an error for a closed PR")
	}
}

func TestDiscoveryReadsOpenPRsTheirFirstCommitsAndAlerts(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	fake := New()
	fake.AddPR(PR{Number: 1, Title: "Bump foo", Body: "Bumps foo.", URL: "https://github.com/owner/repo/pull/1", Labels: []string{"dependencies"}, Draft: true, FirstCommitMessage: "bump foo"})
	fake.AddPR(PR{Number: 2, Author: "octocat", HeadRefName: "feature"})
	fake.AddPR(PR{Number: 3})
	fake.AddPR(PR{Number: 4, State: "MERGED"})
	alert := githubcli.DependabotAlert{Ecosystem: "npm", Package: "foo", Severity: "high"}
	fake.AddAlert(alert)

	want := []githubcli.PullRequest{
		{Number: 3, Author: githubcli.PullRequestAuthor{Login: "app/dependabot"}, HeadRefName: "dependabot/pr-3", BaseRefName: "main"},
		{Number: 2, Author: githubcli.PullRequestAuthor{Login: "octocat"}, HeadRefName: "feature", BaseRefName: "main"},
		{
			Number: 1, Title: "Bump foo", Body: "Bumps foo.", URL: "https://github.com/owner/repo/pull/1", IsDraft: true,
			Author: githubcli.PullRequestAuthor{Login: "app/dependabot"}, Labels: []githubcli.PullRequestLabel{{Name: "dependencies"}},
			HeadRefName: "dependabot/pr-1", BaseRefName: "main",
		},
	}
	if got, err := fake.ListOpenPullRequests(ctx, repository, 10); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ListOpenPullRequests() = %+v, %v; want the open PRs newest first: %+v", got, err, want)
	}
	if got, err := fake.ListOpenPullRequests(ctx, repository, 2); err != nil || !reflect.DeepEqual(got, want[:2]) {
		t.Fatalf("ListOpenPullRequests(limit 2) = %+v, %v; want %+v", got, err, want[:2])
	}

	messages, err := fake.FirstCommitMessages(ctx, repository, []int{1, 3, 9})
	if want := map[int]string{1: "bump foo"}; err != nil || !reflect.DeepEqual(messages, want) {
		t.Fatalf("FirstCommitMessages() = %v, %v; want %v", messages, err, want)
	}
	if got, err := fake.ListOpenDependabotAlerts(ctx, repository); err != nil || !reflect.DeepEqual(got, []githubcli.DependabotAlert{alert}) {
		t.Fatalf("ListOpenDependabotAlerts() = %+v, %v; want %+v", got, err, alert)
	}

	wantCalls := []Call{
		{Op: OpListPRs, Repo: repository, Limit: 10},
		{Op: OpListPRs, Repo: repository, Limit: 2},
		{Op: OpFirstCommits, Repo: repository, Numbers: []int{1, 3, 9}},
		{Op: OpListAlerts, Repo: repository},
	}
	if got := fake.Calls(OpListPRs, OpFirstCommits, OpListAlerts); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("Calls() = %+v, want %+v", got, wantCalls)
	}

	readErr := errors.New("HTTP 403")
	fake.Fail(OpListAlerts, 0, readErr)
	if _, err := fake.ListOpenDependabotAlerts(ctx, repository); !errors.Is(err, readErr) {
		t.Fatalf("ListOpenDependabotAlerts() error = %v, want %v", err, readErr)
	}
}
