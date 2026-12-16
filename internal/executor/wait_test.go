package executor

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
)

// githubWithPR returns a fake holding pr.
func githubWithPR(pr githubtest.PR) *githubtest.GitHub {
	fake := githubtest.New()
	fake.AddPR(pr)
	return fake
}

// githubWithRuns returns a fake whose main branch has runs.
func githubWithRuns(runs ...githubtest.Run) *githubtest.GitHub {
	fake := githubtest.New()
	for _, run := range runs {
		fake.AddRun("main", run)
	}
	return fake
}

// testRunner returns a runner that sends op the calls for testRepo.
func testRunner(op Operator, cfg Config, log *slog.Logger, progress Progress) runner {
	return runner{op: op, repository: testRepo, cfg: cfg, log: log, progress: progress}
}

// waitOn runs one of the executor's waits on fake: for PR #1, whose head branch is feature, or for
// the post-merge CI of merge commit abc123 on main.
type waitOn func(ctx context.Context, fake *githubtest.GitHub, cfg Config) error

func waitOnChecks(ctx context.Context, fake *githubtest.GitHub, cfg Config) error {
	_, err := testRunner(fake, cfg, testLogger(), nopProgress{}).waitForChecks(ctx, 1, false)
	return err
}

// waitOnDependabotRebase requests a Dependabot rebase of PR #1, then waits for it.
func waitOnDependabotRebase(ctx context.Context, fake *githubtest.GitHub, cfg Config) error {
	id, err := fake.CommentOnPR(ctx, testRepo, 1, "@dependabot rebase")
	if err != nil {
		return err
	}
	return testRunner(fake, cfg, testLogger(), nopProgress{}).waitForDependabotRebase(ctx, "main", "feature", 1, id)
}

// acknowledgedOnly is Dependabot acknowledging a Dependabot rebase request at once, but not
// rebasing the branch within a day.
var acknowledgedOnly = githubtest.RebaseResponse{RebaseAfter: 24 * time.Hour}

func waitOnPostMergeCI(ctx context.Context, fake *githubtest.GitHub, cfg Config) error {
	return testRunner(fake, cfg, testLogger(), nopProgress{}).waitForPostMergeCI(ctx, 1, "main", "abc123")
}

// pendingWait is one of the executor's waits, started on a fake whose state keeps it polling until
// it ends some other way.
type pendingWait struct {
	name string
	// op is the call the wait polls.
	op githubtest.Op
	// timeoutErr is the sentinel error the wait returns when it times out.
	timeoutErr error
	newGitHub  func() *githubtest.GitHub
	wait       waitOn
}

// pendingWaits returns each wait, and each way waitForPostMergeCI can keep waiting.
func pendingWaits() []pendingWait {
	return []pendingWait{
		{
			name:       "checks",
			op:         githubtest.OpView,
			timeoutErr: ErrCheckTimeout,
			newGitHub: func() *githubtest.GitHub {
				return githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci"}}})
			},
			wait: waitOnChecks,
		},
		{
			name:       "Dependabot rebase",
			op:         githubtest.OpCompare,
			timeoutErr: ErrDependabotRebaseTimeout,
			newGitHub: func() *githubtest.GitHub {
				return githubWithPR(githubtest.PR{Number: 1, HeadRefName: "feature", BehindBy: 1, RebaseResponse: acknowledgedOnly})
			},
			wait: waitOnDependabotRebase,
		},
		{
			name:       "post-merge CI still running",
			op:         githubtest.OpListRuns,
			timeoutErr: ErrPostMergeTimeout,
			newGitHub: func() *githubtest.GitHub {
				return githubWithRuns(githubtest.Run{Name: "CI", HeadSHA: "abc123"})
			},
			wait: waitOnPostMergeCI,
		},
		{
			name:       "required post-merge CI not started",
			op:         githubtest.OpListRuns,
			timeoutErr: ErrPostMergeTimeout,
			newGitHub:  func() *githubtest.GitHub { return githubWithRuns() },
			wait: func(ctx context.Context, fake *githubtest.GitHub, cfg Config) error {
				cfg.RequirePostMergeCI = true
				return waitOnPostMergeCI(ctx, fake, cfg)
			},
		},
	}
}

func TestWaitsTimeOutAtTheirConfiguredTimeout(t *testing.T) {
	t.Parallel()

	// The post-merge wait has its own timeout; the check and Dependabot rebase waits share CheckTimeout.
	wantElapsed := map[githubtest.Op]time.Duration{
		githubtest.OpView:     95 * time.Second,
		githubtest.OpCompare:  95 * time.Second,
		githubtest.OpListRuns: 75 * time.Second,
	}
	for _, w := range pendingWaits() {
		for _, hang := range []bool{false, true} {
			name := w.name + " while polling"
			if hang {
				name = w.name + " during a call"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				synctest.Test(t, func(t *testing.T) {
					fake := w.newGitHub()
					if hang {
						// The second call hangs, once the first has seen Dependabot's acknowledgement or
						// the running post-merge CI.
						fake.After(5*time.Second, func() { fake.Hang(w.op) })
					}
					cfg := testConfig()
					cfg.CheckTimeout = 95 * time.Second
					cfg.PostMergeTimeout = 75 * time.Second

					start := time.Now()
					err := w.wait(t.Context(), fake, cfg)
					elapsed := time.Since(start)

					if !errors.Is(err, w.timeoutErr) {
						t.Fatalf("error = %v, want %v", err, w.timeoutErr)
					}
					if want := wantElapsed[w.op]; elapsed != want {
						t.Fatalf("timed out after %s, want %s", elapsed, want)
					}
					// Polling every 10s, the wait calls at 0s, 10s, 20s and so on until it times out.
					wantCalls := int(wantElapsed[w.op]/(10*time.Second)) + 1
					if hang {
						wantCalls = 2
					}
					if calls := fake.Calls(w.op); len(calls) != wantCalls {
						t.Fatalf("%s calls = %d, want %d", w.op, len(calls), wantCalls)
					}
				})
			})
		}
	}
}

func TestWaitsReturnContextErrorWhenParentCancelled(t *testing.T) {
	t.Parallel()

	for _, w := range pendingWaits() {
		for _, hang := range []bool{false, true} {
			name := w.name + " while polling"
			if hang {
				name = w.name + " during a call"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				synctest.Test(t, func(t *testing.T) {
					fake := w.newGitHub()
					if hang {
						fake.Hang(w.op)
					}
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					defer time.AfterFunc(15*time.Second, cancel).Stop()

					start := time.Now()
					err := w.wait(ctx, fake, testConfig())
					elapsed := time.Since(start)

					if !errors.Is(err, context.Canceled) {
						t.Fatalf("error = %v, want %v", err, context.Canceled)
					}
					if errors.Is(err, w.timeoutErr) {
						t.Fatalf("error = %v, should not match %v", err, w.timeoutErr)
					}
					if elapsed != 15*time.Second {
						t.Fatalf("returned after %s, want 15s", elapsed)
					}
				})
			})
		}
	}
}

func TestWaitsPollEveryPollInterval(t *testing.T) {
	t.Parallel()

	// Each wait's state settles 35s in. Polling every 15s, the wait sees it on its fourth call.
	tests := []struct {
		name      string
		op        githubtest.Op
		newGitHub func() *githubtest.GitHub
		wait      waitOn
	}{
		{
			name: "checks",
			op:   githubtest.OpView,
			newGitHub: func() *githubtest.GitHub {
				return githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: "success", After: 35 * time.Second}}})
			},
			wait: waitOnChecks,
		},
		{
			name: "Dependabot rebase",
			op:   githubtest.OpCompare,
			newGitHub: func() *githubtest.GitHub {
				return githubWithPR(githubtest.PR{Number: 1, HeadRefName: "feature", BehindBy: 1, RebaseResponse: githubtest.RebaseResponse{RebaseAfter: 35 * time.Second}})
			},
			wait: waitOnDependabotRebase,
		},
		{
			name: "post-merge CI",
			op:   githubtest.OpListRuns,
			newGitHub: func() *githubtest.GitHub {
				return githubWithRuns(githubtest.Run{Name: "CI", HeadSHA: "abc123", Conclusion: "success", After: 35 * time.Second})
			},
			wait: waitOnPostMergeCI,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := tc.newGitHub()
				cfg := testConfig()
				cfg.PollInterval = 15 * time.Second

				start := time.Now()
				if err := tc.wait(t.Context(), fake, cfg); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if elapsed := time.Since(start); elapsed != 45*time.Second {
					t.Fatalf("returned after %s, want 45s", elapsed)
				}
				if calls := fake.Calls(tc.op); len(calls) != 4 {
					t.Fatalf("%s calls = %d, want 4", tc.op, len(calls))
				}
			})
		})
	}
}

func TestWaitForChecks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		checks     []githubtest.Check
		wantErr    bool
		wantErrIs  error
		wantFailed []checkFailure
	}{
		{
			name:   "checks pass immediately",
			checks: []githubtest.Check{{Name: "ci", Conclusion: "success"}, {Name: "lint", Conclusion: "neutral"}},
		},
		{
			name:       "check fails immediately",
			checks:     []githubtest.Check{{Name: "ci", Conclusion: "failure"}},
			wantErr:    true,
			wantErrIs:  ErrCheckFailed,
			wantFailed: []checkFailure{{Name: "ci", Conclusion: "failure"}},
		},
		{
			name: "no checks configured",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := githubWithPR(githubtest.PR{Number: 1, Checks: tc.checks})

				result, err := testRunner(fake, testConfig(), testLogger(), nopProgress{}).waitForChecks(t.Context(), 1, false)

				if tc.wantErr && err == nil {
					t.Fatal("expected error, got nil")
				}
				if !tc.wantErr && err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if tc.wantErrIs != nil && !errors.Is(err, tc.wantErrIs) {
					t.Errorf("error: got %v, want %v", err, tc.wantErrIs)
				}
				if !reflect.DeepEqual(result.Failed, tc.wantFailed) {
					t.Errorf("failed checks: got %#v, want %#v", result.Failed, tc.wantFailed)
				}
			})
		})
	}
}

func TestWaitForChecksTerminalFailureConclusionsReturnErrCheckFailed(t *testing.T) {
	t.Parallel()

	for _, conclusion := range []string{"failure", "cancelled", "timed_out", "action_required", "startup_failure", "stale"} {
		t.Run(conclusion, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: conclusion}}})

				result, err := testRunner(fake, testConfig(), testLogger(), nopProgress{}).waitForChecks(t.Context(), 1, false)
				if !errors.Is(err, ErrCheckFailed) {
					t.Fatalf("error for %q: got %v, want %v", conclusion, err, ErrCheckFailed)
				}
				want := checkFailure{Name: "ci", Conclusion: conclusion}
				if !reflect.DeepEqual(result.Failed, []checkFailure{want}) {
					t.Fatalf("result for %q: got %#v, want %#v", conclusion, result.Failed, []checkFailure{want})
				}
			})
		})
	}
}

func TestWaitForChecksShowChecksReportsPendingDetail(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{
			{Name: "build", Conclusion: "success"},
			{Name: "lint"},
		}})

		cfg := testConfig()
		cfg.CheckTimeout = 25 * time.Second
		cfg.ShowChecks = true
		cfg.ShowTiming = true
		spy := &spyProgress{}

		if _, err := testRunner(fake, cfg, testLogger(), spy).waitForChecks(t.Context(), 1, false); !errors.Is(err, ErrCheckTimeout) {
			t.Fatalf("error = %v, want %v while lint stays pending", err, ErrCheckTimeout)
		}

		spy.mu.Lock()
		defer spy.mu.Unlock()

		want := []string{
			"Waiting for CI on PR #1 [0s elapsed]",
			"Waiting for CI on PR #1 [0s elapsed] — 1/2 checks complete, pending: lint",
			"Waiting for CI on PR #1 [10s elapsed] — 1/2 checks complete, pending: lint",
			"Waiting for CI on PR #1 [20s elapsed] — 1/2 checks complete, pending: lint",
		}
		if !reflect.DeepEqual(spy.statuses, want) {
			t.Fatalf("statuses = %q, want %q", spy.statuses, want)
		}
	})
}

func TestWaitForChecksShowChecksSanitizesCheckNames(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		maliciousName := "lint\x1b[31m\x07"
		fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: maliciousName}}})

		cfg := testConfig()
		cfg.CheckTimeout = 25 * time.Second
		cfg.ShowChecks = true
		spy := &spyProgress{}

		if _, err := testRunner(fake, cfg, testLogger(), spy).waitForChecks(t.Context(), 1, false); !errors.Is(err, ErrCheckTimeout) {
			t.Fatalf("error = %v, want %v while the check stays pending", err, ErrCheckTimeout)
		}

		spy.mu.Lock()
		defer spy.mu.Unlock()

		if len(spy.statuses) < 2 {
			t.Fatalf("statuses = %v, want a pending-check status", spy.statuses)
		}
		for _, s := range spy.statuses {
			if strings.ContainsAny(s, "\x00\x07\x1b\x7f") {
				t.Fatalf("status %q contains unsanitized terminal control bytes from a GitHub-controlled check name", s)
			}
		}
	})
}

func TestWaitForChecksAdminCollectsFailuresAfterAllChecksSettle(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{
			{Context: "ci/context", Conclusion: "failure"},
			{Name: "lint", Conclusion: "cancelled", After: 15 * time.Second},
		}})

		cfg := testConfig()
		cfg.Admin = true

		result, err := testRunner(fake, cfg, testLogger(), nopProgress{}).waitForChecks(t.Context(), 1, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := []checkFailure{
			{Name: "ci/context", Conclusion: "failure"},
			{Name: "lint", Conclusion: "cancelled"},
		}
		if !reflect.DeepEqual(result.Failed, want) {
			t.Fatalf("failed checks: got %#v, want %#v", result.Failed, want)
		}
	})
}

func TestWaitForChecksNonAdminFailsFastOnFirstFailure(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: "failure"}, {Name: "lint"}}})

		result, err := testRunner(fake, testConfig(), testLogger(), nopProgress{}).waitForChecks(t.Context(), 1, false)
		if !errors.Is(err, ErrCheckFailed) {
			t.Fatalf("error: got %v, want %v", err, ErrCheckFailed)
		}

		want := []checkFailure{{Name: "ci", Conclusion: "failure"}}
		if !reflect.DeepEqual(result.Failed, want) {
			t.Fatalf("failed checks: got %#v, want %#v", result.Failed, want)
		}
		if views := fake.Calls(githubtest.OpView); len(views) != 1 {
			t.Fatalf("view calls: got %v, want one", views)
		}
	})
}

func TestWaitForChecksGracePeriod(t *testing.T) {
	t.Parallel()

	passing := []githubtest.Check{{Name: "ci", Conclusion: "success"}}
	failing := []githubtest.Check{{Name: "ci", Conclusion: "failure"}}

	// Each case polls every 10s with a 30s grace period and a 95s timeout.
	tests := []struct {
		name        string
		checks      []githubtest.Check
		freshCommit bool
		admin       bool
		grace       time.Duration
		wantErrIs   error
		wantFailed  []checkFailure
		wantElapsed time.Duration
		wantCalls   int
	}{
		{name: "passing checks on unchanged head are trusted immediately", checks: passing, wantCalls: 1},
		{name: "passing checks on fresh commit wait for grace", checks: passing, freshCommit: true, wantElapsed: 30 * time.Second, wantCalls: 4},
		{name: "no checks wait for grace", wantElapsed: 30 * time.Second, wantCalls: 4},
		{name: "no checks proceed at the first poll after grace", grace: 25 * time.Second, wantElapsed: 30 * time.Second, wantCalls: 4},
		{name: "failed check on fresh commit stops immediately", checks: failing, freshCommit: true, wantErrIs: ErrCheckFailed, wantFailed: []checkFailure{{Name: "ci", Conclusion: "failure"}}, wantCalls: 1},
		{name: "admin failure on fresh commit waits for grace", checks: failing, freshCommit: true, admin: true, wantFailed: []checkFailure{{Name: "ci", Conclusion: "failure"}}, wantElapsed: 30 * time.Second, wantCalls: 4},
		{name: "no checks within grace times out", grace: time.Hour, wantErrIs: ErrCheckTimeout, wantElapsed: 95 * time.Second, wantCalls: 10},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := githubWithPR(githubtest.PR{Number: 1, HeadSHA: "sha-new", Checks: tc.checks})
				cfg := testConfig()
				cfg.CheckTimeout = 95 * time.Second
				cfg.CheckGrace = 30 * time.Second
				if tc.grace != 0 {
					cfg.CheckGrace = tc.grace
				}
				cfg.Admin = tc.admin

				start := time.Now()
				result, err := testRunner(fake, cfg, testLogger(), nopProgress{}).waitForChecks(t.Context(), 1, tc.freshCommit)
				elapsed := time.Since(start)

				if tc.wantErrIs != nil {
					if !errors.Is(err, tc.wantErrIs) {
						t.Fatalf("error = %v, want %v", err, tc.wantErrIs)
					}
				} else {
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					if result.HeadSHA != "sha-new" {
						t.Fatalf("HeadSHA = %q, want sha-new", result.HeadSHA)
					}
				}
				if !reflect.DeepEqual(result.Failed, tc.wantFailed) {
					t.Fatalf("failed checks = %#v, want %#v", result.Failed, tc.wantFailed)
				}
				if elapsed != tc.wantElapsed {
					t.Fatalf("returned after %s, want %s", elapsed, tc.wantElapsed)
				}
				if calls := len(fake.Calls(githubtest.OpView)); calls != tc.wantCalls {
					t.Fatalf("view calls = %d, want %d", calls, tc.wantCalls)
				}
			})
		})
	}
}

func TestWaitForChecksRestartsGraceOnHeadChange(t *testing.T) {
	t.Parallel()

	// Polling every 10s with a 30s grace period, a head pushed at 45s is first seen at the 50s poll,
	// so the wait trusts it no sooner than 80s. Had the grace period kept running from the first
	// poll, the wait would have returned at 50s.
	tests := []struct {
		name        string
		checks      []githubtest.Check
		freshCommit bool
		admin       bool
		repeated    bool
		wantElapsed time.Duration
	}{
		{name: "empty checks on changed head", wantElapsed: 80 * time.Second},
		{name: "empty checks after rebase", freshCommit: true, wantElapsed: 80 * time.Second},
		{name: "passing checks on changed head", checks: []githubtest.Check{{Name: "ci", Conclusion: "success"}}, wantElapsed: 80 * time.Second},
		{name: "passing checks after rebase", checks: []githubtest.Check{{Name: "ci", Conclusion: "success"}}, freshCommit: true, wantElapsed: 80 * time.Second},
		{name: "admin failure on changed head", checks: []githubtest.Check{{Name: "ci", Conclusion: "failure"}}, admin: true, wantElapsed: 80 * time.Second},
		// An intermediate head is pushed at 45s and seen at 50s; the final head is pushed at 85s
		// and seen at 90s.
		{name: "grace restarts on every head change", repeated: true, wantElapsed: 120 * time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				cfg := testConfig()
				cfg.CheckGrace = 30 * time.Second
				cfg.Admin = tc.admin
				running := []githubtest.Check{{Name: "ci"}}
				fake := githubWithPR(githubtest.PR{Number: 1, HeadSHA: "sha-old", Checks: running})
				newHeadAt := 45 * time.Second
				if tc.repeated {
					fake.After(newHeadAt, func() { fake.Push(1, "sha-intermediate", running) })
					newHeadAt = 85 * time.Second
				}
				fake.After(newHeadAt, func() { fake.Push(1, "sha-new", tc.checks) })

				start := time.Now()
				result, err := testRunner(fake, cfg, testLogger(), nopProgress{}).waitForChecks(t.Context(), 1, tc.freshCommit)
				elapsed := time.Since(start)

				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if result.HeadSHA != "sha-new" {
					t.Fatalf("HeadSHA = %q, want sha-new", result.HeadSHA)
				}
				if elapsed != tc.wantElapsed {
					t.Fatalf("trusted new head after %s, want %s", elapsed, tc.wantElapsed)
				}
				if tc.admin && !reflect.DeepEqual(result.Failed, []checkFailure{{Name: "ci", Conclusion: "failure"}}) {
					t.Fatalf("failed checks = %#v, want admin failure", result.Failed)
				}
			})
		})
	}
}

func TestWaitForPostMergeCI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		runs      []githubtest.Run
		later     []githubtest.Run
		cfg       Config
		wantErr   bool
		wantErrIs error
	}{
		{
			name: "post-merge CI passes",
			runs: []githubtest.Run{{Name: "CI", Conclusion: "success", HeadSHA: "abc123"}},
		},
		{
			name:    "post-merge CI fails",
			runs:    []githubtest.Run{{Name: "CI", Conclusion: "failure", HeadSHA: "abc123"}},
			wantErr: true,
		},
		{
			name:    "unrelated runs are ignored until a run for the merge commit completes",
			runs:    []githubtest.Run{{Name: "CI", Event: "push", Conclusion: "success", HeadSHA: "other-sha"}},
			later:   []githubtest.Run{{Name: "CI", Event: "push", Conclusion: "failure", HeadSHA: "abc123"}},
			cfg:     Config{PostMergeGrace: time.Minute},
			wantErr: true,
		},
		{
			name:      "times out when matching SHA never appears and post-merge CI is required",
			runs:      []githubtest.Run{{Name: "CI", Event: "push", Conclusion: "success", HeadSHA: "other-sha"}},
			cfg:       Config{RequirePostMergeCI: true},
			wantErr:   true,
			wantErrIs: ErrPostMergeTimeout,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := githubWithRuns(tc.runs...)
				fake.After(25*time.Second, func() {
					for _, run := range tc.later {
						fake.AddRun("main", run)
					}
				})
				cfg := testConfig()
				cfg.PostMergeGrace = tc.cfg.PostMergeGrace
				cfg.RequirePostMergeCI = tc.cfg.RequirePostMergeCI

				err := testRunner(fake, cfg, testLogger(), nopProgress{}).waitForPostMergeCI(t.Context(), 1, "main", "abc123")

				if tc.wantErr && err == nil {
					t.Fatal("expected error, got nil")
				}
				if !tc.wantErr && err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if tc.wantErrIs != nil && !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("error: got %v, want %v", err, tc.wantErrIs)
				}
			})
		})
	}
}

func TestWaitForPostMergeCITerminalFailureConclusions(t *testing.T) {
	t.Parallel()

	for _, conclusion := range []string{"failure", "cancelled", "timed_out", "action_required", "startup_failure", "stale"} {
		t.Run(conclusion, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := githubWithRuns(githubtest.Run{Name: "CI", Conclusion: conclusion, HeadSHA: "abc123"})

				err := testRunner(fake, testConfig(), testLogger(), nopProgress{}).waitForPostMergeCI(t.Context(), 1, "main", "abc123")
				if err == nil {
					t.Fatalf("expected error for conclusion %q", conclusion)
				}
			})
		})
	}
}

func TestWaitForPostMergeCIReturnsEarlyOnCompletedFailure(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := githubWithRuns(
			githubtest.Run{Name: "failing", Conclusion: "failure", HeadSHA: "abc123"},
			githubtest.Run{Name: "still-running", HeadSHA: "abc123"},
		)

		err := testRunner(fake, testConfig(), testLogger(), nopProgress{}).waitForPostMergeCI(t.Context(), 1, "main", "abc123")
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if polls := fake.Calls(githubtest.OpListRuns); len(polls) != 1 {
			t.Fatalf("expected waitForPostMergeCI to stop after the first failed poll, polls = %v", polls)
		}
	})
}

func TestWaitForPostMergeCIShowChecksSanitizesRunNames(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		maliciousName := "deploy\x1b[31m\x07"
		fake := githubWithRuns(githubtest.Run{Name: maliciousName, HeadSHA: "abc123"})

		cfg := testConfig()
		cfg.PostMergeTimeout = 25 * time.Second
		cfg.ShowChecks = true
		spy := &spyProgress{}

		if err := testRunner(fake, cfg, testLogger(), spy).waitForPostMergeCI(t.Context(), 1, "main", "abc123"); !errors.Is(err, ErrPostMergeTimeout) {
			t.Fatalf("error = %v, want %v while the run stays in progress", err, ErrPostMergeTimeout)
		}

		spy.mu.Lock()
		defer spy.mu.Unlock()

		if len(spy.statuses) < 2 {
			t.Fatalf("statuses = %v, want a pending-run status", spy.statuses)
		}
		for _, s := range spy.statuses {
			if strings.ContainsAny(s, "\x00\x07\x1b\x7f") {
				t.Fatalf("status %q contains unsanitized terminal control bytes from a GitHub-controlled workflow run name", s)
			}
		}
	})
}

func TestWaitForDependabotRebaseAlreadyUpToDate(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		// The branch is up to date without Dependabot acknowledging the request.
		fake := githubWithPR(githubtest.PR{Number: 1, HeadRefName: "feature", RebaseResponse: githubtest.RebaseResponse{Ignored: true}})

		start := time.Now()
		if err := waitOnDependabotRebase(t.Context(), fake, testConfig()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if elapsed := time.Since(start); elapsed != 0 {
			t.Fatalf("returned after %s, want at once", elapsed)
		}
		if compares := fake.Calls(githubtest.OpCompare); len(compares) != 1 {
			t.Fatalf("compare calls = %v, want one", compares)
		}
		if reads := fake.Calls(githubtest.OpListReactions); len(reads) != 0 {
			t.Fatalf("reaction reads = %v, want none", reads)
		}
	})
}

func TestWaitForDependabotRebaseStopsOnAFailedReactionsRead(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		readErr := errors.New("HTTP 502")
		fake := githubWithPR(githubtest.PR{Number: 1, HeadRefName: "feature", BehindBy: 1, RebaseResponse: acknowledgedOnly})
		fake.Fail(githubtest.OpListReactions, 0, readErr)

		err := waitOnDependabotRebase(t.Context(), fake, testConfig())
		if !errors.Is(err, readErr) || err.Error() != "PR #1: reading reactions to the Dependabot rebase request: HTTP 502" {
			t.Fatalf("error = %v, want the failed read", err)
		}
	})
}

func TestWaitForDependabotRebaseCutsOffACallStalledBeforeTheAcknowledgement(t *testing.T) {
	t.Parallel()

	tests := []struct {
		op   githubtest.Op
		want string
	}{
		{op: githubtest.OpCompare, want: "PR #1: polling branch status: context deadline exceeded"},
		{op: githubtest.OpListReactions, want: "PR #1: reading reactions to the Dependabot rebase request: context deadline exceeded"},
	}
	for _, tc := range tests {
		t.Run(string(tc.op), func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := githubWithPR(githubtest.PR{Number: 1, HeadRefName: "feature", BehindBy: 1, RebaseResponse: githubtest.RebaseResponse{Ignored: true}})
				fake.After(5*time.Second, func() { fake.Hang(tc.op) })
				cfg := testConfig()
				cfg.RebaseAcknowledgementGrace = time.Minute

				start := time.Now()
				err := waitOnDependabotRebase(t.Context(), fake, cfg)
				elapsed := time.Since(start)

				// The stalled call leaves unknown whether Dependabot ignored the request, so it is a
				// failed call, which --skip-failed does not set aside.
				if err == nil || err.Error() != tc.want || isPRLocalFailure(err) {
					t.Fatalf("error = %v, want the failed call %q", err, tc.want)
				}
				// The minute of grace, then the 30s a call may run past it.
				if elapsed != 90*time.Second {
					t.Fatalf("returned after %s, want 1m30s", elapsed)
				}
			})
		})
	}
}

func TestWaitForDependabotRebaseReportsProgress(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := githubWithPR(githubtest.PR{Number: 1, HeadRefName: "feature", BehindBy: 3, RebaseResponse: githubtest.RebaseResponse{RebaseAfter: 15 * time.Second}})
		cfg := testConfig()
		cfg.ShowChecks = true
		cfg.ShowTiming = true
		spy := &spyProgress{}

		id, err := fake.CommentOnPR(t.Context(), testRepo, 1, "@dependabot rebase")
		if err != nil {
			t.Fatalf("CommentOnPR() error = %v", err)
		}
		if err := testRunner(fake, cfg, testLogger(), spy).waitForDependabotRebase(t.Context(), "main", "feature", 1, id); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		spy.mu.Lock()
		defer spy.mu.Unlock()
		want := []string{
			"Waiting for Dependabot rebase on PR #1 [0s elapsed]",
			"Waiting for Dependabot rebase on PR #1 [0s elapsed] — behind by 3 commit(s)",
			"Waiting for Dependabot rebase on PR #1 [10s elapsed] — behind by 3 commit(s)",
		}
		if !reflect.DeepEqual(spy.statuses, want) {
			t.Fatalf("statuses = %q, want %q", spy.statuses, want)
		}
	})
}

func TestWaitForPostMergeCIWithoutRunsForMergeCommit(t *testing.T) {
	t.Parallel()

	pushHistory := githubtest.Run{Name: "CI", Event: "push", Conclusion: "success", HeadSHA: "older-sha"}
	dependabotUpdate := githubtest.Run{Name: "go_modules in /. - Update #1", Event: "dynamic", HeadSHA: "abc123"}

	// Each case polls every 10s.
	tests := []struct {
		name        string
		runs        []githubtest.Run
		hang        bool
		grace       time.Duration
		timeout     time.Duration
		require     bool
		wantErrIs   error
		wantElapsed time.Duration
		// wantWaited is the wait the no-runs warning reports, or empty when it must not warn.
		wantWaited string
	}{
		{name: "no push history still waits for grace", runs: []githubtest.Run{{Name: "Nightly", Event: "schedule", Conclusion: "success", HeadSHA: "older-sha"}}, grace: 2 * time.Minute, timeout: time.Hour, wantElapsed: 2 * time.Minute, wantWaited: "2m0s"},
		{name: "no runs at all still waits for grace", grace: 2 * time.Minute, timeout: time.Hour, wantElapsed: 2 * time.Minute, wantWaited: "2m0s"},
		{name: "push CI that never starts continues after grace", runs: []githubtest.Run{pushHistory}, grace: 2 * time.Minute, timeout: time.Hour, wantElapsed: 2 * time.Minute, wantWaited: "2m0s"},
		{name: "push CI that never starts continues at timeout before grace", runs: []githubtest.Run{pushHistory}, grace: time.Hour, timeout: 95 * time.Second, wantElapsed: 95 * time.Second, wantWaited: "1m35s"},
		{name: "listing that hangs continues at timeout before grace", hang: true, grace: time.Hour, timeout: 95 * time.Second, wantElapsed: 95 * time.Second, wantWaited: "1m35s"},
		{name: "managed dynamic runs are not waited on", runs: []githubtest.Run{pushHistory, dependabotUpdate}, grace: 2 * time.Minute, timeout: time.Hour, wantElapsed: 2 * time.Minute, wantWaited: "2m0s"},
		{name: "required post-merge CI times out", runs: []githubtest.Run{pushHistory}, grace: 10 * time.Second, timeout: 95 * time.Second, require: true, wantErrIs: ErrPostMergeTimeout, wantElapsed: 95 * time.Second},
		{name: "required post-merge CI ignores missing push history", grace: 10 * time.Second, timeout: 95 * time.Second, require: true, wantErrIs: ErrPostMergeTimeout, wantElapsed: 95 * time.Second},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := githubWithRuns(tc.runs...)
				if tc.hang {
					fake.Hang(githubtest.OpListRuns)
				}
				cfg := testConfig()
				cfg.PostMergeTimeout = tc.timeout
				cfg.PostMergeGrace = tc.grace
				cfg.RequirePostMergeCI = tc.require
				var logBuf bytes.Buffer
				log := slog.New(slog.NewTextHandler(&logBuf, nil))

				start := time.Now()
				err := testRunner(fake, cfg, log, nopProgress{}).waitForPostMergeCI(t.Context(), 1, "main", "abc123")
				elapsed := time.Since(start)

				if tc.wantErrIs != nil {
					if !errors.Is(err, tc.wantErrIs) {
						t.Fatalf("error = %v, want %v", err, tc.wantErrIs)
					}
				} else if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if elapsed != tc.wantElapsed {
					t.Fatalf("returned after %s, want %s", elapsed, tc.wantElapsed)
				}
				const warning = `msg="no post-merge workflow runs started for merge commit; continuing"`
				warned := strings.Contains(logBuf.String(), warning)
				if tc.wantWaited == "" && warned {
					t.Fatalf("log output = %q, want no no-runs warning", logBuf.String())
				}
				if tc.wantWaited != "" && (!warned || !strings.Contains(logBuf.String(), "waited="+tc.wantWaited)) {
					t.Fatalf("log output = %q, want the no-runs warning with waited=%s", logBuf.String(), tc.wantWaited)
				}
			})
		})
	}
}

func TestWaitForPostMergeCIDetectsLatePushRunWithoutPushHistory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		runs []githubtest.Run
	}{
		{name: "empty snapshot"},
		{name: "only scheduled runs", runs: []githubtest.Run{{Name: "Nightly", Event: "schedule", HeadSHA: "older-sha"}}},
		{name: "only manual runs", runs: []githubtest.Run{{Name: "Manual", Event: "workflow_dispatch", HeadSHA: "older-sha"}}},
		{name: "only managed runs", runs: []githubtest.Run{{Name: "Dependabot", Event: "dynamic", HeadSHA: "abc123", Conclusion: "failure"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := githubWithRuns(tc.runs...)
				fake.After(25*time.Second, func() {
					fake.AddRun("main", githubtest.Run{Name: "CI", Event: "push", HeadSHA: "abc123", Conclusion: "failure", After: 15 * time.Second})
				})
				cfg := testConfig()
				cfg.PostMergeGrace = time.Minute
				err := testRunner(fake, cfg, testLogger(), nopProgress{}).waitForPostMergeCI(t.Context(), 1, "main", "abc123")
				if !errors.Is(err, ErrPostMergeCIFailed) || !strings.Contains(err.Error(), `run "CI" failed`) {
					t.Fatalf("error = %v, want late push failure", err)
				}
			})
		})
	}
}

func TestWaitForPostMergeCIIgnoresFailedManagedRuns(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fake := githubWithRuns(
			githubtest.Run{Name: "npm_and_yarn in /. - Update #7", Event: "dynamic", Conclusion: "failure", HeadSHA: "abc123"},
			githubtest.Run{Name: "CI", Event: "push", Conclusion: "success", HeadSHA: "abc123"},
		)
		cfg := testConfig()
		cfg.PostMergeGrace = time.Minute
		if err := testRunner(fake, cfg, testLogger(), nopProgress{}).waitForPostMergeCI(t.Context(), 1, "main", "abc123"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
