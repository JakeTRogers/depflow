package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
	"github.com/JakeTRogers/depflow/v3/internal/merge"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// testRepo is the repository every executor test runs against.
var testRepo = repo.MustParse("owner/repo", repo.DefaultHost)

// passing is a check that has already passed.
var passing = []githubtest.Check{{Name: "ci", Conclusion: "success"}}

// newGitHub returns a fake holding prs, where merging into main starts post-merge CI that passes.
func newGitHub(prs ...githubtest.PR) *githubtest.GitHub {
	fake := githubtest.New()
	for _, pr := range prs {
		fake.AddPR(pr)
	}
	fake.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "success"})
	return fake
}

// openPR is PR number, open, up to date and mergeable, with passing checks.
func openPR(number int) githubtest.PR {
	return githubtest.PR{Number: number, Checks: passing}
}

// behindPR is PR number, open and mergeable with passing checks, but one commit behind its base,
// where Dependabot answers a Dependabot rebase request as response describes.
func behindPR(number int, response githubtest.RebaseResponse) githubtest.PR {
	pr := openPR(number)
	pr.BehindBy = 1
	pr.RebaseResponse = response
	return pr
}

func newTestPlan(prs ...dependabot.PR) planner.Plan {
	items := make([]planner.PlannedPR, len(prs))
	for i, pr := range prs {
		items[i] = planner.PlannedPR{PR: pr, Bucket: planner.BucketPatch, Reason: "test"}
	}
	return planner.Plan{Items: items}
}

// planOf plans the PRs numbered numbers, in that order.
func planOf(numbers ...int) planner.Plan {
	prs := make([]dependabot.PR, len(numbers))
	for i, number := range numbers {
		prs[i] = dependabot.PR{Number: number, Title: fmt.Sprintf("bump %d", number)}
	}
	return newTestPlan(prs...)
}

// testConfig merges with a merge commit, polls every ten seconds and gives each wait ten minutes,
// with no grace periods. Tests run on a testing/synctest bubble's virtual clock, so the durations
// cost no real time.
func testConfig() Config {
	return Config{
		MergeMethod:      merge.MustParseMethod("merge"),
		PollInterval:     10 * time.Second,
		CheckTimeout:     10 * time.Minute,
		PostMergeDelay:   5 * time.Second,
		PostMergeTimeout: 10 * time.Minute,
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

// approvalsAndMerges lists the approve and merge calls fake received, in order.
func approvalsAndMerges(fake *githubtest.GitHub) string {
	return fmt.Sprint(fake.Calls(githubtest.OpApprove, githubtest.OpMerge))
}

func TestMergePolicyChanges(t *testing.T) {
	t.Parallel()
	for _, afterWait := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			policyErr := errors.New("method disabled")
			fake := newGitHub(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: "success", After: 2 * time.Millisecond}}})
			wantChecks := 1
			if afterWait {
				// The method is disabled while the PR's checks are still running.
				fake.After(time.Millisecond, func() { fake.Fail(githubtest.OpCheckMergeAllowed, 0, policyErr) })
				wantChecks = 2
			} else {
				fake.Fail(githubtest.OpCheckMergeAllowed, 0, policyErr)
			}

			_, err := Run(t.Context(), fake, planOf(1), testRepo, testConfig(), nil, nil)
			if !errors.Is(err, policyErr) || len(fake.Calls(githubtest.OpApprove, githubtest.OpMerge, githubtest.OpComment)) != 0 {
				t.Fatalf("afterWait=%v: %v, calls %v", afterWait, err, fake.Calls())
			}
			if checks := fake.Calls(githubtest.OpCheckMergeAllowed); len(checks) != wantChecks {
				t.Fatalf("afterWait=%v: policy checks = %v, want %d", afterWait, checks, wantChecks)
			}
		})
	}
}

func TestMergeGuardsRunForEveryPR(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake := newGitHub(openPR(1), openPR(2))

		if _, err := Run(t.Context(), fake, planOf(1, 2), testRepo, testConfig(), nil, nil); err != nil {
			t.Fatal(err)
		}
		// Each PR, the first included, is checked before its branch is compared or updated, then
		// again after its final comparison, just before approval.
		want := "[check-merge-allowed #1 compare dependabot/pr-1 compare dependabot/pr-1 check-merge-allowed #1 approve #1 merge #1 " +
			"check-merge-allowed #2 compare dependabot/pr-2 compare dependabot/pr-2 check-merge-allowed #2 approve #2 merge #2]"
		if got := fmt.Sprint(fake.Calls(githubtest.OpCheckMergeAllowed, githubtest.OpCompare, githubtest.OpApprove, githubtest.OpMerge)); got != want {
			t.Fatalf("calls = %s\nwant    %s", got, want)
		}
	})
}

func TestMergeMethodsPostMergeCI(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"merge", "squash", "rebase"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				fake := newGitHub(openPR(1), openPR(2))
				fake.AddRun("main", githubtest.Run{Name: "CI", Conclusion: "failure", HeadSHA: "old-pr-head"})
				cfg := testConfig()
				cfg.MergeMethod = merge.MustParseMethod(method)
				result, err := Run(t.Context(), fake, planOf(1, 2), testRepo, cfg, nil, nil)
				var methods []string
				for _, call := range fake.Calls(githubtest.OpMerge) {
					methods = append(methods, call.Method.String())
				}
				if err != nil || len(result.Merged()) != 2 || strings.Join(methods, ",") != method+","+method {
					t.Fatalf("%+v, %v, methods=%v", result, err, methods)
				}
			})
		})
	}
}

func TestRunNeedsAMergeMethod(t *testing.T) {
	t.Parallel()
	fake := newGitHub(openPR(1))
	cfg := testConfig()
	cfg.MergeMethod = merge.Method{}
	result, err := Run(t.Context(), fake, planOf(1), testRepo, cfg, nil, nil)
	if !errors.Is(err, merge.ErrNoMethod) {
		t.Fatalf("Run error = %v, want %v", err, merge.ErrNoMethod)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Fatalf("calls = %v, want none for the zero merge method", calls)
	}
	if result == nil || len(result.Processed) != 0 {
		t.Fatalf("result = %+v, want an empty result", result)
	}
}

func TestRun(t *testing.T) {
	t.Parallel()

	behind := func(pr githubtest.PR) githubtest.PR {
		pr.BehindBy = 1
		return pr
	}
	conflicting := openPR(1)
	conflicting.Mergeable = "CONFLICTING"
	slowChecks := githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: "success", After: 2 * time.Millisecond}}}

	tests := []struct {
		name            string
		prs             []githubtest.PR
		setup           func(*githubtest.GitHub)
		cancelled       bool
		wantMerged      int
		wantClosed      int
		wantFailed      bool
		wantErr         bool
		wantErrIs       []error
		wantFailedErrIs []error
		wantCalls       string
		wantComments    string
	}{
		{
			name:         "happy path merges all PRs",
			prs:          []githubtest.PR{openPR(1), behind(openPR(2))},
			wantMerged:   2,
			wantCalls:    "[approve #1 merge #1 approve #2 merge #2]",
			wantComments: "[comment #2]",
		},
		{
			name:       "PR closed during run is left unmerged",
			prs:        []githubtest.PR{{Number: 1, State: "MERGED"}, openPR(2)},
			wantMerged: 1,
			wantClosed: 1,
			wantCalls:  "[approve #2 merge #2]",
		},
		{
			name:         "branch behind triggers rebase comment",
			prs:          []githubtest.PR{behind(openPR(1))},
			wantMerged:   1,
			wantCalls:    "[approve #1 merge #1]",
			wantComments: "[comment #1]",
		},
		{
			name:       "rebase comment failure stops execution",
			prs:        []githubtest.PR{behind(openPR(1))},
			setup:      func(fake *githubtest.GitHub) { fake.Fail(githubtest.OpComment, 1, errors.New("permission denied")) },
			wantFailed: true,
			wantErr:    true,
			wantCalls:  "[]",
		},
		{
			name:       "approval failure stops execution before merge",
			prs:        []githubtest.PR{openPR(1)},
			setup:      func(fake *githubtest.GitHub) { fake.Fail(githubtest.OpApprove, 1, errors.New("review denied")) },
			wantFailed: true,
			wantErr:    true,
			wantCalls:  "[approve #1]",
		},
		{
			name:            "CI check failure stops execution",
			prs:             []githubtest.PR{{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: "failure"}}}},
			wantFailed:      true,
			wantErr:         true,
			wantErrIs:       []error{ErrExecutionFailed, ErrCheckFailed},
			wantFailedErrIs: []error{ErrCheckFailed},
			wantCalls:       "[]",
		},
		{
			name:            "merge conflict stops execution",
			prs:             []githubtest.PR{conflicting},
			wantFailed:      true,
			wantErr:         true,
			wantErrIs:       []error{ErrExecutionFailed, ErrMergeConflict},
			wantFailedErrIs: []error{ErrMergeConflict},
			wantCalls:       "[]",
		},
		{
			name: "branch behind base just before merge stops execution",
			prs:  []githubtest.PR{slowChecks},
			// The base moves on while the PR's checks are still running.
			setup:           func(fake *githubtest.GitHub) { fake.After(time.Millisecond, func() { fake.AdvanceBase("main") }) },
			wantFailed:      true,
			wantErr:         true,
			wantErrIs:       []error{ErrExecutionFailed, ErrBranchBehind},
			wantFailedErrIs: []error{ErrBranchBehind},
			wantCalls:       "[]",
		},
		{
			name:       "cancelled context returns error",
			prs:        []githubtest.PR{openPR(1)},
			cancelled:  true,
			wantFailed: true,
			wantErr:    true,
			wantErrIs:  []error{context.Canceled},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := newGitHub(tc.prs...)
				if tc.setup != nil {
					tc.setup(fake)
				}
				var numbers []int
				for _, pr := range tc.prs {
					numbers = append(numbers, pr.Number)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.cancelled {
					cancel()
				}

				result, err := Run(ctx, fake, planOf(numbers...), testRepo, testConfig(), testLogger(), nopProgress{})

				if tc.wantErr && err == nil {
					t.Fatal("expected error, got nil")
				}
				if !tc.wantErr && !tc.wantFailed && err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				for _, want := range tc.wantErrIs {
					if !errors.Is(err, want) {
						t.Errorf("returned error: got %v, want error matching %v", err, want)
					}
				}

				if merged := result.Merged(); len(merged) != tc.wantMerged {
					t.Errorf("merged count: got %d, want %d", len(merged), tc.wantMerged)
				}

				closed := 0
				for _, pr := range result.Processed {
					if pr.Outcome == OutcomeClosedDuringRun {
						closed++
					}
				}
				if closed != tc.wantClosed {
					t.Errorf("closed during run count: got %d, want %d", closed, tc.wantClosed)
				}

				if tc.wantFailed {
					failed := result.Failed()
					if failed == nil {
						t.Fatal("expected a failed PR result")
					}
					for _, want := range tc.wantFailedErrIs {
						if !errors.Is(failed.Error, want) {
							t.Errorf("failed error: got %v, want error matching %v", failed.Error, want)
						}
					}
				}

				if got := approvalsAndMerges(fake); tc.wantCalls != "" && got != tc.wantCalls {
					t.Errorf("approve and merge calls: got %s, want %s", got, tc.wantCalls)
				}
				if tc.wantComments != "" {
					comments := fake.Calls(githubtest.OpComment)
					if got := fmt.Sprint(comments); got != tc.wantComments {
						t.Errorf("comment calls: got %s, want %s", got, tc.wantComments)
					}
					for _, comment := range comments {
						if comment.Body != "@dependabot rebase" {
							t.Errorf("comment body: got %q, want %q", comment.Body, "@dependabot rebase")
						}
					}
				}
			})
		})
	}
}

func TestRunGivesDependabotOneGracePeriodToAcknowledgeARebaseRequest(t *testing.T) {
	t.Parallel()

	// Each case gives Dependabot one minute to acknowledge the request and ten for the rebase.
	tests := []struct {
		name         string
		pollInterval time.Duration
		response     githubtest.RebaseResponse
		// wantErr is what PR #1 fails with, or nil when it merges.
		wantErr error
		// wantElapsed is when PR #1 fails, or merges once its branch is up to date.
		wantElapsed time.Duration
		// wantReads is how many times the request's reactions are read.
		wantReads int
	}{
		{
			name:     "acknowledged as the grace period ends",
			response: githubtest.RebaseResponse{AckAfter: time.Minute, RebaseAfter: 2 * time.Minute},
			// Reactions are read at 0s, 10s, ... 60s, when the acknowledgement shows.
			wantElapsed: 2 * time.Minute,
			wantReads:   7,
		},
		{
			name:        "acknowledged after the grace period",
			response:    githubtest.RebaseResponse{AckAfter: 61 * time.Second, RebaseAfter: 2 * time.Minute},
			wantErr:     ErrDependabotRebaseIgnored,
			wantElapsed: time.Minute,
			wantReads:   7,
		},
		{
			name:        "ignored",
			response:    githubtest.RebaseResponse{Ignored: true},
			wantErr:     ErrDependabotRebaseIgnored,
			wantElapsed: time.Minute,
			wantReads:   7,
		},
		{
			name:         "ignored while polling less often than the grace period",
			pollInterval: 45 * time.Second,
			response:     githubtest.RebaseResponse{Ignored: true},
			wantErr:      ErrDependabotRebaseIgnored,
			// Reactions are read at 0s, 45s and, when the grace period ends, 60s.
			wantElapsed: time.Minute,
			wantReads:   3,
		},
		{
			name:        "acknowledged but still behind at the check timeout",
			response:    githubtest.RebaseResponse{RebaseAfter: time.Hour},
			wantErr:     ErrDependabotRebaseTimeout,
			wantElapsed: 10 * time.Minute,
			wantReads:   1,
		},
		{
			name:     "rebased before any acknowledgement",
			response: githubtest.RebaseResponse{AckAfter: time.Hour, RebaseAfter: 25 * time.Second},
			// The branch is up to date when compared at 30s, so reactions are no longer read.
			wantElapsed: 30 * time.Second,
			wantReads:   3,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := newGitHub(behindPR(1, tc.response))
				cfg := testConfig()
				cfg.RebaseAcknowledgementGrace = time.Minute
				if tc.pollInterval != 0 {
					cfg.PollInterval = tc.pollInterval
				}

				result, err := Run(t.Context(), fake, planOf(1), testRepo, cfg, testLogger(), nopProgress{})

				if len(result.Processed) != 1 {
					t.Fatalf("processed = %+v, want PR #1", result.Processed)
				}
				pr := result.Processed[0]
				if got := pr.Duration; got != tc.wantElapsed {
					t.Errorf("PR #1 took %s, want %s", got, tc.wantElapsed)
				}
				if reads := fake.Calls(githubtest.OpListReactions); len(reads) != tc.wantReads {
					t.Errorf("reaction reads = %d, want %d", len(reads), tc.wantReads)
				}
				if tc.wantErr == nil {
					if err != nil || pr.Outcome != OutcomeMerged {
						t.Fatalf("Run() error = %v, outcome = %s; want PR #1 merged", err, pr.Outcome)
					}
					return
				}
				if pr.Outcome != OutcomeFailed || !errors.Is(pr.Error, tc.wantErr) || !errors.Is(err, tc.wantErr) {
					t.Fatalf("outcome = %s, PR error = %v, Run() error = %v; want PR #1 failed with %v", pr.Outcome, pr.Error, err, tc.wantErr)
				}
				if got := approvalsAndMerges(fake); got != "[]" {
					t.Fatalf("approve and merge calls = %s, want none", got)
				}
			})
		})
	}
}

// TestPRErrorNamesThePROnceWhenADependabotRebaseFails checks the text that goes to the log.
func TestPRErrorNamesThePROnceWhenADependabotRebaseFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		response githubtest.RebaseResponse
		want     string
	}{
		{response: githubtest.RebaseResponse{Ignored: true}, want: "PR #1: Dependabot ignored the Dependabot rebase request"},
		{response: githubtest.RebaseResponse{RebaseAfter: time.Hour}, want: "PR #1: Dependabot rebase timeout exceeded"},
	}
	for _, tc := range tests {
		t.Run(tc.want, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				result, err := Run(t.Context(), newGitHub(behindPR(1, tc.response)), planOf(1), testRepo, testConfig(), testLogger(), nopProgress{})
				if err == nil {
					t.Fatal("Run() error = nil, want PR #1 to fail")
				}
				if failed := result.Failed(); failed == nil || failed.Error.Error() != tc.want {
					t.Fatalf("Failed() = %+v, want PR #1 failed with %q", failed, tc.want)
				}
			})
		})
	}
}

func TestRunCountsOnlyDependabotsThumbsUpAsAcknowledgement(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := newGitHub(behindPR(1, githubtest.RebaseResponse{Ignored: true}))
		// The request is comment 1. Someone else approves of it, and Dependabot only looks at it.
		fake.After(time.Second, func() {
			fake.React(1, "octocat", "+1")
			fake.React(1, "dependabot[bot]", "eyes")
		})
		cfg := testConfig()
		cfg.RebaseAcknowledgementGrace = time.Minute

		result, err := Run(t.Context(), fake, planOf(1), testRepo, cfg, testLogger(), nopProgress{})
		if !errors.Is(err, ErrDependabotRebaseIgnored) || result.Processed[0].Duration != time.Minute {
			t.Fatalf("Run() error = %v after %s, want %v after 1m", err, result.Processed[0].Duration, ErrDependabotRebaseIgnored)
		}
	})
}

func TestRunPostMergeDelayHonorsContextCancellation(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := newGitHub(openPR(1), openPR(2))
		cfg := testConfig()
		cfg.PostMergeDelay = time.Minute

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		// PR #1 merges at once, so the run is halfway through the post-merge delay when cancelled.
		defer time.AfterFunc(30*time.Second, cancel).Stop()

		start := time.Now()
		result, err := Run(ctx, fake, planOf(1, 2), testRepo, cfg, testLogger(), nopProgress{})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error: got %v, want %v", err, context.Canceled)
		}
		if elapsed := time.Since(start); elapsed != 30*time.Second {
			t.Fatalf("Run returned after %s, want 30s", elapsed)
		}
		if len(result.Processed) != 1 {
			t.Fatalf("processed count: got %d, want 1", len(result.Processed))
		}
		if result.Processed[0].Outcome != OutcomeMerged {
			t.Fatalf("first PR status: got %s, want %s", result.Processed[0].Outcome, OutcomeMerged)
		}
		if got := approvalsAndMerges(fake); got != "[approve #1 merge #1]" {
			t.Fatalf("approve and merge calls: got %s, want [approve #1 merge #1]", got)
		}
		if polls := fake.Calls(githubtest.OpListRuns); len(polls) != 0 {
			t.Fatalf("list-runs calls = %v, want none before the delay ends", polls)
		}
	})
}

// cancelOnPoll is a Progress that calls cancel when a wait, which reports status first as it starts
// and then after each poll, has polled once.
type cancelOnPoll struct {
	nopProgress
	status string
	cancel func()
	seen   int
}

func (c *cancelOnPoll) SetStatus(status string) {
	if strings.HasPrefix(status, c.status) {
		c.seen++
		if c.seen == 2 {
			c.cancel()
		}
	}
}

// TestRunCancelledDuringAWaitIsNotATimeout cancels a run in each of its waits, just before the wait
// sleeps until its next poll. A cancellation also ends the context that carries the wait's timeout,
// and which of the two a wait sees first is up to chance, so each case repeats.
func TestRunCancelledDuringAWaitIsNotATimeout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		status  string
		pr      githubtest.PR
		outcome Outcome
		// after is when the wait polls for the first time, and so when the run ends.
		after time.Duration
	}{
		{name: "Dependabot rebase", status: "Waiting for Dependabot rebase", pr: behindPR(1, acknowledgedOnly), outcome: OutcomeFailed},
		{name: "checks", status: "Waiting for CI", pr: githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci"}}}, outcome: OutcomeFailed},
		{name: "post-merge CI that has not started", status: "Waiting for post-merge CI", pr: githubtest.PR{Number: 1, BaseRefName: "idle"}, outcome: OutcomeMerged, after: 5 * time.Second},
		{name: "post-merge CI", status: "Waiting for post-merge CI", pr: githubtest.PR{Number: 1, BaseRefName: "busy"}, outcome: OutcomeMerged, after: 5 * time.Second},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			for range 50 {
				synctest.Test(t, func(t *testing.T) {
					fake := newGitHub(test.pr, openPR(2))
					fake.SetPostMergeCI("busy", githubtest.Run{Name: "CI"})
					cfg := testConfig()
					cfg.PostMergeGrace = time.Minute
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()

					start := time.Now()
					result, err := Run(ctx, fake, planOf(1, 2), testRepo, cfg, nil, &cancelOnPoll{status: test.status, cancel: cancel})
					if !errors.Is(err, context.Canceled) || len(result.Processed) != 1 {
						t.Fatalf("Run() error = %v after %d PRs, want it cancelled at #1", err, len(result.Processed))
					}
					if elapsed := time.Since(start); elapsed != test.after {
						t.Fatalf("Run returned after %s, want %s", elapsed, test.after)
					}
					if got := result.Processed[0]; got.Outcome != test.outcome || (got.Error != nil && !errors.Is(got.Error, context.Canceled)) {
						t.Fatalf("result of #1 = %s, %v; want %s", got.Outcome, got.Error, test.outcome)
					}
				})
			}
		})
	}
}

func TestRunCancelledWhileConfirmingAMergeRecordsItMerged(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := newGitHub(openPR(1), openPR(2))
		// PR #1 merges at once; the view that confirms it, after the 5s post-merge delay, hangs.
		fake.After(time.Second, func() { fake.Hang(githubtest.OpView) })

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		defer time.AfterFunc(30*time.Second, cancel).Stop()

		start := time.Now()
		result, err := Run(ctx, fake, planOf(1, 2), testRepo, testConfig(), testLogger(), nopProgress{})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error: got %v, want %v", err, context.Canceled)
		}
		if errors.Is(err, ErrExecutionFailed) {
			t.Fatalf("error = %v, want the cancellation, not an execution failure", err)
		}
		if elapsed := time.Since(start); elapsed != 30*time.Second {
			t.Fatalf("Run returned after %s, want 30s", elapsed)
		}
		if len(result.Processed) != 1 || result.Processed[0].Outcome != OutcomeMerged {
			t.Fatalf("processed: got %+v, want PR #1 %s", result.Processed, OutcomeMerged)
		}
	})
}

func TestRunNilLoggerUsesNoopLogger(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		result, err := Run(t.Context(), newGitHub(openPR(1)), planOf(1), testRepo, testConfig(), nil, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(result.Processed) != 1 {
			t.Fatalf("processed count: got %d, want 1", len(result.Processed))
		}
		if result.Processed[0].Outcome != OutcomeMerged {
			t.Fatalf("status: got %s, want %s", result.Processed[0].Outcome, OutcomeMerged)
		}
	})
}

func TestRunAdminOverrideContinuesAfterFailedChecks(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := newGitHub(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: "failure"}, {Name: "lint", Conclusion: "success"}}})

		var logBuf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
		cfg := testConfig()
		cfg.Admin = true

		result, err := Run(t.Context(), fake, planOf(1), testRepo, cfg, log, nopProgress{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(result.Merged()) != 1 {
			t.Fatalf("merged count: got %d, want 1", len(result.Merged()))
		}
		if got := approvalsAndMerges(fake); got != "[approve #1 merge #1]" {
			t.Fatalf("approve and merge calls: got %s, want [approve #1 merge #1]", got)
		}
		if merge := fake.Calls(githubtest.OpMerge)[0]; !merge.Admin {
			t.Fatalf("merge call = %+v, want an admin merge", merge)
		}

		logOutput := logBuf.String()
		if !strings.Contains(logOutput, "admin override: continuing despite failed CI checks") {
			t.Fatalf("log output = %q, want admin override summary warning", logOutput)
		}
		if !strings.Contains(logOutput, "admin override: bypassed failed check") {
			t.Fatalf("log output = %q, want per-check admin override warning", logOutput)
		}
		if !strings.Contains(logOutput, "check=ci") {
			t.Fatalf("log output = %q, want failed check name", logOutput)
		}
	})
}

type spyProgress struct {
	mu       sync.Mutex
	statuses []string
	incs     int
	// incrementedAt records when each Increment happened.
	incrementedAt []time.Time
	// steps holds each Step as "#NUMBER STEP".
	steps    []string
	warnings []string
	// onFinished, when set, is called with each result handed over.
	onFinished func(PRResult)
}

func (s *spyProgress) SetStatus(status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statuses = append(s.statuses, status)
}

func (s *spyProgress) Increment() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.incs++
	s.incrementedAt = append(s.incrementedAt, time.Now())
}

func (s *spyProgress) Step(number int, step string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps = append(s.steps, fmt.Sprintf("#%d %s", number, step))
}

func (s *spyProgress) Warn(warning string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.warnings = append(s.warnings, warning)
}

func (s *spyProgress) Finished(result PRResult) {
	if s.onFinished != nil {
		s.onFinished(result)
	}
}

// TestRunHandsOverEachResultBeforeTheNextPRStarts sets PR #2 aside, finds #3 closed, and stops at
// #4, whose approval is refused, before it reaches #5.
func TestRunHandsOverEachResultBeforeTheNextPRStarts(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := newGitHub(
			openPR(1),
			githubtest.PR{Number: 2, Checks: []githubtest.Check{{Name: "ci", Conclusion: "failure"}}},
			githubtest.PR{Number: 3, State: "CLOSED"},
			openPR(4),
			openPR(5),
		)
		fake.Fail(githubtest.OpApprove, 4, errors.New("review not allowed"))
		cfg := testConfig()
		cfg.SkipFailed = true

		var finished []string
		spy := &spyProgress{onFinished: func(result PRResult) {
			views := fake.Calls(githubtest.OpView)
			finished = append(finished, fmt.Sprintf("#%d %s at %s, after %s", result.Item.PR.Number, result.Outcome, result.Duration, views[len(views)-1]))
		}}
		result, err := Run(t.Context(), fake, planOf(1, 2, 3, 4, 5), testRepo, cfg, nil, spy)
		if err == nil {
			t.Fatal("Run() error = nil, want the run to stop at #4")
		}

		// #1's post-merge CI is looked at after the 5s delay, and the others take no time at all.
		want := []string{
			"#1 merged at 5s, after view #1",
			"#2 failed at 0s, after view #2",
			"#3 closed during run at 0s, after view #3",
			"#4 failed at 0s, after view #4",
		}
		if !slices.Equal(finished, want) {
			t.Errorf("handed over\n%s\nwant\n%s", strings.Join(finished, "\n"), strings.Join(want, "\n"))
		}
		if len(result.Processed) != len(want) {
			t.Errorf("processed = %+v, want the results handed over", result.Processed)
		}
	})
}

// TestReason pins what a result says of each way a PR, or its post-merge CI, can fail: which call
// failed, if one did, but never the PR, which the result names already, nor the sentinel error when
// the rest says it.
func TestReason(t *testing.T) {
	t.Parallel()

	// failing makes op fail as it does in a githubcli.Client, whose errors say which call failed.
	failing := func(op githubtest.Op) func(*githubtest.GitHub) {
		return func(fake *githubtest.GitHub) {
			fake.Fail(op, 0, &githubcli.OperationError{PR: 1, Operation: "asking GitHub", Err: errors.New("HTTP 502")})
		}
	}
	// afterMerge applies change once PR #1 has merged, during the 5s before its post-merge CI is
	// looked at.
	afterMerge := func(change func(*githubtest.GitHub)) func(*githubtest.GitHub) {
		return func(fake *githubtest.GitHub) { fake.After(time.Second, func() { change(fake) }) }
	}
	slow := githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: "success", After: time.Millisecond}}}
	conflicting := openPR(1)
	conflicting.Mergeable = "CONFLICTING"
	postMergeRun := func(run githubtest.Run) func(*githubtest.GitHub) {
		return func(fake *githubtest.GitHub) { fake.SetPostMergeCI("main", run) }
	}

	tests := []struct {
		name  string
		pr    githubtest.PR
		setup func(*githubtest.GitHub)
		// cancelAfter cancels the run this long after it starts.
		cancelAfter time.Duration
		outcome     Outcome
		want        string
	}{
		{name: "failed check", pr: githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "test", Conclusion: "failure"}}}, want: `check "test" failed`},
		{name: "check timeout", pr: githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "test"}}}, want: "CI check timeout exceeded"},
		{name: "Dependabot rebase ignored", pr: behindPR(1, githubtest.RebaseResponse{Ignored: true}), want: "Dependabot ignored the Dependabot rebase request"},
		{name: "Dependabot rebase timeout", pr: behindPR(1, acknowledgedOnly), want: "Dependabot rebase timeout exceeded"},
		{name: "Dependabot rebase request fails", pr: behindPR(1, githubtest.RebaseResponse{}), setup: failing(githubtest.OpComment), want: "asking GitHub: HTTP 502"},
		{name: "reactions read fails", pr: behindPR(1, acknowledgedOnly), setup: failing(githubtest.OpListReactions), want: "reading reactions to the Dependabot rebase request: HTTP 502"},
		{name: "reactions read hangs", pr: behindPR(1, acknowledgedOnly), setup: func(fake *githubtest.GitHub) { fake.Hang(githubtest.OpListReactions) }, want: "reading reactions to the Dependabot rebase request: GitHub took too long to answer"},
		{name: "conflict", pr: conflicting, want: "merge conflict detected"},
		{name: "new commit", pr: slow, setup: func(fake *githubtest.GitHub) {
			fake.OnView(func(seen githubcli.PRDetail) {
				if seen.StatusCheckRollup[0].Conclusion == "success" {
					fake.Push(1, "sha-later", passing)
				}
			})
		}, want: "checks passed for pr-1-head but head is now sha-later"},
		{name: "fell behind", pr: slow, setup: func(fake *githubtest.GitHub) {
			fake.After(time.Millisecond, func() { fake.AdvanceBase("main") })
		}, want: "branch is 1 commit behind base just before merge"},
		{name: "view fails", pr: openPR(1), setup: failing(githubtest.OpView), want: "asking GitHub: HTTP 502"},
		{name: "checks read fails", pr: slow, setup: func(fake *githubtest.GitHub) {
			fake.After(time.Millisecond, func() { failing(githubtest.OpView)(fake) })
		}, want: "polling checks: HTTP 502"},
		{name: "merge queue", pr: openPR(1), setup: func(fake *githubtest.GitHub) {
			fake.Fail(githubtest.OpCheckMergeAllowed, 0, githubcli.ErrMergeQueueUnsupported)
		}, want: "queue-managed merging is not supported by depflow (including --admin)"},
		{name: "merge fails", pr: openPR(1), setup: failing(githubtest.OpMerge), want: "asking GitHub: HTTP 502"},
		{name: "cancelled", pr: githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "test"}}}, cancelAfter: 30 * time.Second, want: "interrupted"},

		{name: "post-merge run fails", pr: openPR(1), setup: postMergeRun(githubtest.Run{Name: "CI", Conclusion: "failure"}), outcome: OutcomeMergedPostMergeCIFailed, want: `run "CI" failed on branch main`},
		{name: "post-merge timeout", pr: openPR(1), setup: postMergeRun(githubtest.Run{Name: "CI"}), outcome: OutcomeMergedPostMergeCIFailed, want: "timed out on branch main"},
		{name: "post-merge runs read fails", pr: openPR(1), setup: failing(githubtest.OpListRuns), outcome: OutcomeMergedPostMergeCIFailed, want: "asking GitHub: HTTP 502"},
		{name: "confirming the merge fails", pr: openPR(1), setup: afterMerge(failing(githubtest.OpView)), outcome: OutcomeMergedPostMergeCIFailed, want: "confirming the merge: HTTP 502"},
		{name: "cancelled after the merge", pr: openPR(1), setup: postMergeRun(githubtest.Run{Name: "CI"}), cancelAfter: 30 * time.Second, outcome: OutcomeMerged, want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := newGitHub(test.pr, openPR(2))
				if test.setup != nil {
					test.setup(fake)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if test.cancelAfter != 0 {
					defer time.AfterFunc(test.cancelAfter, cancel).Stop()
				}
				result, err := Run(ctx, fake, planOf(1, 2), testRepo, testConfig(), nil, nil)
				if err == nil || len(result.Processed) != 1 {
					t.Fatalf("Run() = %+v, %v; want it to stop at #1", result, err)
				}
				outcome := test.outcome
				if outcome == "" {
					outcome = OutcomeFailed
				}
				got := result.Processed[0]
				if got.Outcome != outcome || got.Reason() != test.want {
					t.Errorf("outcome %s, reason %q; want %s, %q", got.Outcome, got.Reason(), outcome, test.want)
				}
			})
		})
	}
}

// TestRunErrorSaysWhatEndedTheRun checks the text of Run's error, which leaves the reasons to the
// results, and that the error still wraps what went wrong.
func TestRunErrorSaysWhatEndedTheRun(t *testing.T) {
	t.Parallel()

	failingCheck := func(number int) githubtest.PR {
		return githubtest.PR{Number: number, Checks: []githubtest.Check{{Name: "ci", Conclusion: "failure"}}}
	}
	refused := errors.New("review not allowed")
	tests := []struct {
		name       string
		prs        []githubtest.PR
		setup      func(*githubtest.GitHub)
		skipFailed bool
		cancel     time.Duration
		want       string
		wantIs     []error
		wantIsNot  error
	}{
		{name: "failed check", prs: []githubtest.PR{openPR(1), failingCheck(2)}, want: "run stopped at PR #2", wantIs: []error{ErrExecutionFailed, ErrCheckFailed}},
		{name: "failed call", prs: []githubtest.PR{openPR(1)}, setup: func(fake *githubtest.GitHub) { fake.Fail(githubtest.OpApprove, 1, refused) }, want: "run stopped at PR #1", wantIs: []error{refused}, wantIsNot: ErrExecutionFailed},
		{name: "failed post-merge CI", prs: []githubtest.PR{openPR(1), openPR(2)}, setup: func(fake *githubtest.GitHub) {
			fake.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "failure"})
		}, want: "run stopped at PR #1", wantIs: []error{ErrExecutionFailed}},
		{name: "one set aside", prs: []githubtest.PR{failingCheck(1), openPR(2)}, skipFailed: true, want: "1 PR set aside after failing: #1", wantIs: []error{ErrExecutionFailed}},
		{name: "two set aside", prs: []githubtest.PR{failingCheck(1), openPR(2), failingCheck(3)}, skipFailed: true, want: "2 PRs set aside after failing: #1, #3", wantIs: []error{ErrExecutionFailed}},
		{
			name: "stopped after one was set aside", prs: []githubtest.PR{failingCheck(1), openPR(2)}, setup: func(fake *githubtest.GitHub) { fake.Fail(githubtest.OpApprove, 2, refused) }, skipFailed: true,
			want: "run stopped at PR #2; 1 PR set aside after failing: #1", wantIs: []error{refused},
		},
		{name: "interrupted before the merge", prs: []githubtest.PR{{Number: 1, Checks: []githubtest.Check{{Name: "ci"}}}}, cancel: 30 * time.Second, want: "run interrupted", wantIs: []error{context.Canceled}, wantIsNot: ErrExecutionFailed},
		{
			name: "interrupted after the merge", prs: []githubtest.PR{openPR(1), openPR(2)}, setup: func(fake *githubtest.GitHub) { fake.SetPostMergeCI("main", githubtest.Run{Name: "CI"}) }, cancel: 30 * time.Second,
			want: "run interrupted", wantIs: []error{context.Canceled}, wantIsNot: ErrExecutionFailed,
		},
		{name: "interrupted after one was set aside", prs: []githubtest.PR{failingCheck(1), {Number: 2, Checks: []githubtest.Check{{Name: "ci"}}}}, skipFailed: true, cancel: 30 * time.Second, want: "run interrupted", wantIs: []error{context.Canceled}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := newGitHub(test.prs...)
				if test.setup != nil {
					test.setup(fake)
				}
				var numbers []int
				for _, pr := range test.prs {
					numbers = append(numbers, pr.Number)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if test.cancel != 0 {
					defer time.AfterFunc(test.cancel, cancel).Stop()
				}
				cfg := testConfig()
				cfg.SkipFailed = test.skipFailed

				_, err := Run(ctx, fake, planOf(numbers...), testRepo, cfg, nil, nil)
				if err == nil || err.Error() != test.want {
					t.Fatalf("Run() error = %v, want %q", err, test.want)
				}
				for _, want := range test.wantIs {
					if !errors.Is(err, want) {
						t.Errorf("errors.Is(err, %v) = false, want true", want)
					}
				}
				if test.wantIsNot != nil && errors.Is(err, test.wantIsNot) {
					t.Errorf("errors.Is(err, %v) = true, want false", test.wantIsNot)
				}
			})
		})
	}
}

// TestRunReportsEachStep takes PR #1 through every step, and PR #2, the last one, through what it
// has no checks and no post-merge CI for.
func TestRunReportsEachStep(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		rebased := behindPR(1, githubtest.RebaseResponse{AckAfter: time.Second, RebaseAfter: 15 * time.Second})
		fake := newGitHub(rebased, githubtest.PR{Number: 2})
		cfg := testConfig()
		cfg.RebaseAcknowledgementGrace = time.Minute
		spy := &spyProgress{}

		if _, err := Run(t.Context(), fake, planOf(1, 2), testRepo, cfg, testLogger(), spy); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		want := []string{
			"#1 branch is 1 commit behind base, requesting a Dependabot rebase",
			"#1 Dependabot rebase accepted",
			"#1 branch is up to date",
			"#1 checks passed",
			"#1 merged",
			"#1 post-merge CI passed",
			"#2 no checks reported",
			"#2 merged",
		}
		if !slices.Equal(spy.steps, want) {
			t.Errorf("steps =\n%s\nwant\n%s", strings.Join(spy.steps, "\n"), strings.Join(want, "\n"))
		}
		if len(spy.warnings) != 0 {
			t.Errorf("warnings = %v, want none", spy.warnings)
		}
	})
}

// TestRunWarnsAboutAMergeThatNothingChecked covers the two merges a run goes on from although CI
// did not pass: an admin merge, and one whose merge commit starts no workflow run.
func TestRunWarnsAboutAMergeThatNothingChecked(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		failing := githubtest.PR{Number: 1, Checks: []githubtest.Check{
			{Name: "test", Conclusion: "failure"}, {Name: "build", Conclusion: "success"}, {Context: "lint", Conclusion: "cancelled"},
		}}
		fake := newGitHub(failing, openPR(2))
		fake.SetPostMergeCI("main")
		cfg := testConfig()
		cfg.Admin = true
		cfg.PostMergeGrace = 2 * time.Minute
		spy := &spyProgress{}
		var logBuf bytes.Buffer

		if _, err := Run(t.Context(), fake, planOf(1, 2), testRepo, cfg, slog.New(slog.NewTextHandler(&logBuf, nil)), spy); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		want := []string{
			"merging #1 despite failed checks: test, lint",
			"no post-merge workflow run started for #1 within 2m0s; continuing",
		}
		if !slices.Equal(spy.warnings, want) {
			t.Errorf("warnings = %q, want %q", spy.warnings, want)
		}
		if steps := []string{"#1 merged", "#2 checks passed", "#2 merged"}; !slices.Equal(spy.steps, steps) {
			t.Errorf("steps = %q, want %q", spy.steps, steps)
		}
		if record := `msg="no post-merge workflow runs started for merge commit; continuing" number=1 branch=main`; !strings.Contains(logBuf.String(), record) {
			t.Errorf("log output = %s, want it to contain %s", logBuf.String(), record)
		}
	})
}

func TestRunCountsAMergedPRWhenItMerges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		postMergeCI    string
		wantIncrements string
	}{
		// PR #2 was closed before the run reached it, which happens once #1's post-merge CI passes.
		{name: "post-merge CI passes", postMergeCI: "success", wantIncrements: "[0s 1m20s]"},
		{name: "post-merge CI fails", postMergeCI: "failure", wantIncrements: "[0s]"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				cfg := testConfig()
				cfg.PostMergeDelay = time.Minute
				fake := newGitHub(openPR(1), githubtest.PR{Number: 2, State: "MERGED"})
				// Merging PR #1 starts post-merge CI that completes 80s later.
				fake.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: test.postMergeCI, After: 80 * time.Second})

				start := time.Now()
				spy := &spyProgress{}
				result, _ := Run(t.Context(), fake, planOf(1, 2), testRepo, cfg, testLogger(), spy)

				// PR #1 merges at once and counts then, not once its post-merge CI completes.
				var increments []time.Duration
				for _, at := range spy.incrementedAt {
					increments = append(increments, at.Sub(start))
				}
				if got := fmt.Sprint(increments); got != test.wantIncrements {
					t.Fatalf("increments at %s, want %s", got, test.wantIncrements)
				}
				if got, want := result.Processed[0].Duration, 80*time.Second; got != want {
					t.Fatalf("PR #1 duration = %s, want %s including its post-merge CI", got, want)
				}
			})
		})
	}
}

func TestRunProgressUpdates(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := newGitHub(githubtest.PR{Number: 10, State: "MERGED"}, openPR(20))

		spy := &spyProgress{}
		var logBuf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&logBuf, nil))
		result, err := Run(t.Context(), fake, planOf(10, 20), testRepo, testConfig(), log, spy)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if len(result.Processed) != 2 {
			t.Fatalf("processed: got %d, want 2", len(result.Processed))
		}

		spy.mu.Lock()
		defer spy.mu.Unlock()

		if spy.incs != 2 {
			t.Errorf("increment calls: got %d, want 2", spy.incs)
		}

		for _, want := range []string{
			"PR #10 closed during run",
			"Merged PR #20",
			"Merged PR #20 (last PR, skipping post-merge CI wait)",
		} {
			if !slices.Contains(spy.statuses, want) {
				t.Errorf("expected status %q, got: %v", want, spy.statuses)
			}
		}
		if want := `msg="PR closed during run" number=10 state=MERGED`; !strings.Contains(logBuf.String(), want) {
			t.Errorf("log output = %q, want it to contain %q", logBuf.String(), want)
		}
	})
}

func TestRunPostMergeFailureRecordsMergedPostMergeCIFailed(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := newGitHub(openPR(1), openPR(2))
		fake.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "failure"})

		result, err := Run(t.Context(), fake, planOf(1, 2), testRepo, testConfig(), testLogger(), nopProgress{})
		if !errors.Is(err, ErrExecutionFailed) {
			t.Fatalf("error: got %v, want %v", err, ErrExecutionFailed)
		}
		if len(result.Processed) != 1 {
			t.Fatalf("processed count: got %d, want 1", len(result.Processed))
		}
		if result.Processed[0].Outcome != OutcomeMergedPostMergeCIFailed {
			t.Fatalf("outcome: got %s, want %s", result.Processed[0].Outcome, OutcomeMergedPostMergeCIFailed)
		}
		if failed := result.Failed(); failed != nil {
			t.Fatalf("Failed() = %+v, want nil for a PR that merged", failed)
		}
		if errors.Is(result.Processed[0].Error, ErrPostMergeTimeout) {
			t.Fatalf("error: got %v, want non-timeout post-merge failure", result.Processed[0].Error)
		}
		if got := approvalsAndMerges(fake); got != "[approve #1 merge #1]" {
			t.Fatalf("approve and merge calls: got %s, want [approve #1 merge #1]", got)
		}
	})
}

func TestRunRecordedDurationIncludesPostMergeDelayAndWait(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.PollInterval = 10 * time.Second
		cfg.PostMergeDelay = time.Minute

		fake := newGitHub(openPR(1), githubtest.PR{Number: 2, State: "MERGED"})
		// Merging PR #1 starts post-merge CI that completes 80s later.
		fake.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "success", After: 80 * time.Second})

		result, err := Run(t.Context(), fake, planOf(1, 2), testRepo, cfg, testLogger(), nopProgress{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(result.Processed) != 2 {
			t.Fatalf("processed count: got %d, want 2", len(result.Processed))
		}

		// PR #1 merges at once, waits out the one-minute delay, then sees post-merge CI running at
		// 60s and 70s and complete at 80s.
		if got, want := result.Processed[0].Duration, 80*time.Second; got != want {
			t.Fatalf("PR #1 duration = %s, want %s", got, want)
		}
		if polls := fake.Calls(githubtest.OpListRuns); len(polls) != 3 {
			t.Fatalf("list-runs calls = %v, want 3", polls)
		}
	})
}

func TestRunPinsVerifiedHeadCommit(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := newGitHub(githubtest.PR{Number: 1, HeadSHA: "sha-verified", Checks: passing})

		result, err := Run(t.Context(), fake, planOf(1), testRepo, testConfig(), nil, nil)
		if err != nil || len(result.Merged()) != 1 {
			t.Fatalf("Run() = %+v, %v", result, err)
		}
		if merges := fake.Calls(githubtest.OpMerge); len(merges) != 1 || merges[0].HeadSHA != "sha-verified" {
			t.Fatalf("merge calls = %+v, want one pinned to sha-verified", merges)
		}
	})
}

func TestRunStopsWhenHeadChangesAfterChecks(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := newGitHub(githubtest.PR{Number: 1, HeadSHA: "sha-verified", Checks: []githubtest.Check{{Name: "ci", Conclusion: "success", After: time.Millisecond}}})
		// A new commit lands the moment the checks are seen passing, before the PR is merged.
		fake.OnView(func(seen githubcli.PRDetail) {
			if seen.HeadRefOid == "sha-verified" && seen.StatusCheckRollup[0].Conclusion == "success" {
				fake.Push(1, "sha-pushed-later", passing)
			}
		})

		result, err := Run(t.Context(), fake, planOf(1), testRepo, testConfig(), nil, nil)
		if !errors.Is(err, ErrHeadChanged) {
			t.Fatalf("error = %v, want %v", err, ErrHeadChanged)
		}
		if got := approvalsAndMerges(fake); got != "[]" {
			t.Fatalf("approve and merge calls = %s; want none", got)
		}
		if failed := result.Failed(); failed == nil || failed.Item.PR.Number != 1 {
			t.Fatalf("Failed() = %+v, want PR #1", failed)
		}
	})
}

func TestRunSkipFailedSetsAsidePRLocalFailures(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		conflicting := openPR(3)
		conflicting.Mergeable = "CONFLICTING"
		fake := newGitHub(
			githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: "failure"}}},
			openPR(2),
			conflicting,
			behindPR(4, githubtest.RebaseResponse{Ignored: true}),
			behindPR(5, githubtest.RebaseResponse{RebaseAfter: time.Hour}),
		)
		cfg := testConfig()
		cfg.SkipFailed = true

		result, err := Run(t.Context(), fake, planOf(1, 2, 3, 4, 5), testRepo, cfg, nil, nil)
		if !errors.Is(err, ErrExecutionFailed) || !strings.Contains(err.Error(), "4 PRs set aside after failing: #1, #3, #4, #5") {
			t.Fatalf("error = %v, want set-aside summary", err)
		}
		if merges := fmt.Sprint(fake.Calls(githubtest.OpMerge)); merges != "[merge #2]" {
			t.Fatalf("merge calls = %s, want [merge #2]", merges)
		}
		var failed []int
		for _, pr := range result.FailedPRs() {
			failed = append(failed, pr.Item.PR.Number)
		}
		if fmt.Sprint(failed) != "[1 3 4 5]" || len(result.Merged()) != 1 {
			t.Fatalf("failed = %v, merged = %d; want [1 3 4 5] and 1", failed, len(result.Merged()))
		}
		for i, want := range []error{ErrCheckFailed, ErrMergeConflict, ErrDependabotRebaseIgnored, ErrDependabotRebaseTimeout} {
			if got := result.FailedPRs()[i].Error; !errors.Is(got, want) {
				t.Errorf("failure %d error = %v, want %v", i, got, want)
			}
		}
	})
}

func TestRunSkipFailedStillStopsOnOtherFailures(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	cfg.SkipFailed = true

	t.Run("approval rejected", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			approveErr := errors.New("review not allowed")
			fake := newGitHub(openPR(1), openPR(2))
			fake.Fail(githubtest.OpApprove, 1, approveErr)
			_, err := Run(t.Context(), fake, planOf(1, 2), testRepo, cfg, nil, nil)
			if approvals := fmt.Sprint(fake.Calls(githubtest.OpApprove)); !errors.Is(err, approveErr) || approvals != "[approve #1]" {
				t.Fatalf("error = %v, approvals = %s; want stop at #1", err, approvals)
			}
		})
	})

	t.Run("post-merge CI failed", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			fake := newGitHub(openPR(1), openPR(2))
			fake.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "failure"})
			result, err := Run(t.Context(), fake, planOf(1, 2), testRepo, cfg, nil, nil)
			if !errors.Is(err, ErrExecutionFailed) || len(result.Processed) != 1 {
				t.Fatalf("error = %v, processed = %d; want stop after #1", err, len(result.Processed))
			}
		})
	})
}
