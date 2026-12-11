package executor

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JakeTRogers/depflow/internal/githubtest"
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
			ctx := context.Background()
			log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
			fake := githubWithPR(githubtest.PR{Number: 1, Checks: tc.checks})

			result, err := waitForChecks(ctx, fake, testRepo, 1, false, testConfig(), log, nopProgress{})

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
	}
}

func TestWaitForChecksTerminalFailureConclusionsReturnErrCheckFailed(t *testing.T) {
	t.Parallel()

	for _, conclusion := range []string{"failure", "cancelled", "timed_out", "action_required", "startup_failure", "stale"} {
		t.Run(conclusion, func(t *testing.T) {
			t.Parallel()

			fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: conclusion}}})

			log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
			result, err := waitForChecks(context.Background(), fake, testRepo, 1, false, testConfig(), log, nopProgress{})
			if !errors.Is(err, ErrCheckFailed) {
				t.Fatalf("error for %q: got %v, want %v", conclusion, err, ErrCheckFailed)
			}
			want := checkFailure{Name: "ci", Conclusion: conclusion}
			if !reflect.DeepEqual(result.Failed, []checkFailure{want}) {
				t.Fatalf("result for %q: got %#v, want %#v", conclusion, result.Failed, []checkFailure{want})
			}
		})
	}
}

func TestWaitForChecksShowChecksReportsPendingDetail(t *testing.T) {
	t.Parallel()

	fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{
		{Name: "build", Conclusion: "success"},
		{Name: "lint"},
	}})

	cfg := testConfig()
	cfg.CheckTimeout = 20 * time.Millisecond
	cfg.ShowChecks = true
	cfg.ShowTiming = true
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	spy := &spyProgress{}

	if _, err := waitForChecks(context.Background(), fake, testRepo, 1, false, cfg, log, spy); !errors.Is(err, ErrCheckTimeout) {
		t.Fatalf("error = %v, want %v while lint stays pending", err, ErrCheckTimeout)
	}

	spy.mu.Lock()
	defer spy.mu.Unlock()

	found := false
	for _, s := range spy.statuses {
		if strings.Contains(s, "pending: lint") && strings.Contains(s, "elapsed]") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("statuses = %v, want one with pending check detail and elapsed timing", spy.statuses)
	}
}

func TestWaitForChecksShowChecksSanitizesCheckNames(t *testing.T) {
	t.Parallel()

	maliciousName := "lint\x1b[31m\x07"
	fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: maliciousName}}})

	cfg := testConfig()
	cfg.CheckTimeout = 20 * time.Millisecond
	cfg.ShowChecks = true
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	spy := &spyProgress{}

	if _, err := waitForChecks(context.Background(), fake, testRepo, 1, false, cfg, log, spy); !errors.Is(err, ErrCheckTimeout) {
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
}

func TestWaitForChecksAdminCollectsFailuresAfterAllChecksSettle(t *testing.T) {
	t.Parallel()

	fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{
		{Context: "ci/context", Conclusion: "failure"},
		{Name: "lint", Conclusion: "cancelled", After: 20 * time.Millisecond},
	}})

	cfg := testConfig()
	cfg.CheckTimeout = 5 * time.Second
	cfg.Admin = true
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))

	result, err := waitForChecks(context.Background(), fake, testRepo, 1, false, cfg, log, nopProgress{})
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
}

func TestWaitForChecksNonAdminFailsFastOnFirstFailure(t *testing.T) {
	t.Parallel()

	fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci", Conclusion: "failure"}, {Name: "lint"}}})

	cfg := testConfig()
	cfg.Admin = false
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))

	result, err := waitForChecks(context.Background(), fake, testRepo, 1, false, cfg, log, nopProgress{})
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
}

func TestWaitForChecksTimeoutReturnsErrCheckTimeout(t *testing.T) {
	t.Parallel()

	fake := githubWithPR(githubtest.PR{Number: 1, Checks: []githubtest.Check{{Name: "ci"}}})

	cfg := Config{PollInterval: time.Millisecond, CheckTimeout: 5 * time.Millisecond}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	_, err := waitForChecks(context.Background(), fake, testRepo, 1, false, cfg, log, nopProgress{})
	if !errors.Is(err, ErrCheckTimeout) {
		t.Fatalf("error: got %v, want %v", err, ErrCheckTimeout)
	}
}

func TestWaitForChecksParentCancellationReturnsContextError(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	fake := githubWithPR(githubtest.PR{Number: 1})

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	_, err := waitForChecks(ctx, fake, testRepo, 1, false, testConfig(), log, nopProgress{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error: got %v, want %v", err, context.Canceled)
	}
	if errors.Is(err, ErrCheckTimeout) {
		t.Fatalf("error: got %v, should not match %v", err, ErrCheckTimeout)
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
			cfg:  testConfig(),
		},
		{
			name:    "post-merge CI fails",
			runs:    []githubtest.Run{{Name: "CI", Conclusion: "failure", HeadSHA: "abc123"}},
			cfg:     testConfig(),
			wantErr: true,
		},
		{
			name:    "unrelated runs are ignored until a run for the merge commit completes",
			runs:    []githubtest.Run{{Name: "CI", Event: "push", Conclusion: "success", HeadSHA: "other-sha"}},
			later:   []githubtest.Run{{Name: "CI", Event: "push", Conclusion: "failure", HeadSHA: "abc123"}},
			cfg:     Config{PollInterval: time.Millisecond, PostMergeTimeout: 5 * time.Second, PostMergeGrace: time.Second},
			wantErr: true,
		},
		{
			name:      "times out when matching SHA never appears and post-merge CI is required",
			runs:      []githubtest.Run{{Name: "CI", Event: "push", Conclusion: "success", HeadSHA: "other-sha"}},
			cfg:       Config{PollInterval: time.Millisecond, PostMergeTimeout: 5 * time.Millisecond, RequirePostMergeCI: true},
			wantErr:   true,
			wantErrIs: ErrPostMergeTimeout,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
			fake := githubWithRuns(tc.runs...)
			fake.After(5*time.Millisecond, func() {
				for _, run := range tc.later {
					fake.AddRun("main", run)
				}
			})

			err := waitForPostMergeCI(ctx, fake, testRepo, "main", "abc123", tc.cfg, log, nopProgress{})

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
	}
}

func TestWaitForPostMergeCITerminalFailureConclusions(t *testing.T) {
	t.Parallel()

	for _, conclusion := range []string{"failure", "cancelled", "timed_out", "action_required", "startup_failure", "stale"} {
		t.Run(conclusion, func(t *testing.T) {
			t.Parallel()

			fake := githubWithRuns(githubtest.Run{Name: "CI", Conclusion: conclusion, HeadSHA: "abc123"})

			log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
			err := waitForPostMergeCI(context.Background(), fake, testRepo, "main", "abc123", testConfig(), log, nopProgress{})
			if err == nil {
				t.Fatalf("expected error for conclusion %q", conclusion)
			}
		})
	}
}

func TestWaitForPostMergeCIReturnsEarlyOnCompletedFailure(t *testing.T) {
	t.Parallel()

	fake := githubWithRuns(
		githubtest.Run{Name: "failing", Conclusion: "failure", HeadSHA: "abc123"},
		githubtest.Run{Name: "still-running", HeadSHA: "abc123"},
	)

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	err := waitForPostMergeCI(context.Background(), fake, testRepo, "main", "abc123", testConfig(), log, nopProgress{})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if polls := fake.Calls(githubtest.OpListRuns); len(polls) != 1 {
		t.Fatalf("expected waitForPostMergeCI to stop after the first failed poll, polls = %v", polls)
	}
}

func TestWaitForPostMergeCIShowChecksSanitizesRunNames(t *testing.T) {
	t.Parallel()

	maliciousName := "deploy\x1b[31m\x07"
	fake := githubWithRuns(githubtest.Run{Name: maliciousName, HeadSHA: "abc123"})

	cfg := testConfig()
	cfg.PostMergeTimeout = 20 * time.Millisecond
	cfg.ShowChecks = true
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	spy := &spyProgress{}

	if err := waitForPostMergeCI(context.Background(), fake, testRepo, "main", "abc123", cfg, log, spy); !errors.Is(err, ErrPostMergeTimeout) {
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
}

func TestWaitForBranchUpdate(t *testing.T) {
	t.Parallel()

	t.Run("already up to date", func(t *testing.T) {
		t.Parallel()
		fake := githubWithPR(githubtest.PR{Number: 1, HeadRefName: "feature"})
		cfg := Config{PollInterval: time.Millisecond, CheckTimeout: time.Second}
		log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
		err := waitForBranchUpdate(context.Background(), fake, testRepo, "main", "feature", 1, cfg, log, nopProgress{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("behind then clean", func(t *testing.T) {
		t.Parallel()
		fake := githubWithPR(githubtest.PR{Number: 1, HeadRefName: "feature", BehindBy: 1})
		fake.After(5*time.Millisecond, func() { fake.Rebase(1) })
		cfg := Config{PollInterval: time.Millisecond, CheckTimeout: time.Second}
		log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
		err := waitForBranchUpdate(context.Background(), fake, testRepo, "main", "feature", 1, cfg, log, nopProgress{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("timeout while behind", func(t *testing.T) {
		t.Parallel()
		fake := githubWithPR(githubtest.PR{Number: 1, HeadRefName: "feature", BehindBy: 1})
		cfg := Config{PollInterval: time.Millisecond, CheckTimeout: 5 * time.Millisecond}
		log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
		err := waitForBranchUpdate(context.Background(), fake, testRepo, "main", "feature", 1, cfg, log, nopProgress{})
		if err == nil {
			t.Fatal("expected timeout error")
		}
		if !errors.Is(err, ErrBranchUpdateTimeout) {
			t.Fatalf("error: got %v, want %v", err, ErrBranchUpdateTimeout)
		}
	})
}

func TestWaitForChecksGracePeriod(t *testing.T) {
	t.Parallel()

	passing := []githubtest.Check{{Name: "ci", Conclusion: "success"}}
	failing := []githubtest.Check{{Name: "ci", Conclusion: "failure"}}

	tests := []struct {
		name        string
		checks      []githubtest.Check
		freshCommit bool
		grace       time.Duration
		wantErrIs   error
		wantMinWait time.Duration
		wantCalls   int
	}{
		{name: "passing checks on existing commit are trusted immediately", checks: passing, grace: time.Hour, wantCalls: 1},
		{name: "passing checks on fresh commit wait for grace", checks: passing, freshCommit: true, grace: 20 * time.Millisecond, wantMinWait: 20 * time.Millisecond},
		{name: "no checks wait for grace", grace: 20 * time.Millisecond, wantMinWait: 20 * time.Millisecond},
		{name: "failed check on fresh commit stops immediately", checks: failing, freshCommit: true, grace: time.Hour, wantErrIs: ErrCheckFailed, wantCalls: 1},
		{name: "no checks within grace times out", grace: time.Hour, wantErrIs: ErrCheckTimeout},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := githubWithPR(githubtest.PR{Number: 1, HeadSHA: "sha-new", Checks: tc.checks})
			cfg := testConfig()
			cfg.CheckGrace = tc.grace
			log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))

			start := time.Now()
			result, err := waitForChecks(context.Background(), fake, testRepo, 1, tc.freshCommit, cfg, log, nopProgress{})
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
			if elapsed < tc.wantMinWait {
				t.Fatalf("returned after %s, want at least %s", elapsed, tc.wantMinWait)
			}
			if calls := len(fake.Calls(githubtest.OpView)); tc.wantCalls > 0 && calls != tc.wantCalls {
				t.Fatalf("view calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}

func TestWaitForChecksRestartsGraceOnHeadChange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		checks      []githubtest.Check
		freshCommit bool
		admin       bool
		repeated    bool
	}{
		{name: "empty checks on changed head"},
		{name: "empty checks after rebase", freshCommit: true},
		{name: "passing checks on changed head", checks: []githubtest.Check{{Name: "ci", Conclusion: "success"}}},
		{name: "passing checks after rebase", checks: []githubtest.Check{{Name: "ci", Conclusion: "success"}}, freshCommit: true},
		{name: "admin failure on changed head", checks: []githubtest.Check{{Name: "ci", Conclusion: "failure"}}, admin: true},
		{name: "grace restarts on every head change", repeated: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := testConfig()
			cfg.CheckGrace = 20 * time.Millisecond
			cfg.CheckTimeout = time.Second
			cfg.Admin = tc.admin
			running := []githubtest.Check{{Name: "ci"}}
			fake := githubWithPR(githubtest.PR{Number: 1, HeadSHA: "sha-old", Checks: running})
			// Each new head lands only after the grace period for the previous one has passed.
			delay := cfg.CheckGrace + 10*time.Millisecond
			if tc.repeated {
				fake.After(delay, func() { fake.Push(1, "sha-intermediate", running) })
				delay *= 2
			}
			var newHeadPushedAt time.Time
			fake.After(delay, func() {
				newHeadPushedAt = time.Now()
				fake.Push(1, "sha-new", tc.checks)
			})

			result, err := waitForChecks(context.Background(), fake, testRepo, 1, tc.freshCommit, cfg, testLogger(), nopProgress{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result.HeadSHA != "sha-new" {
				t.Fatalf("HeadSHA = %q, want sha-new", result.HeadSHA)
			}
			if elapsed := time.Since(newHeadPushedAt); elapsed < cfg.CheckGrace {
				t.Fatalf("trusted new head after %s, want at least %s", elapsed, cfg.CheckGrace)
			}
			if tc.admin && !reflect.DeepEqual(result.Failed, []checkFailure{{Name: "ci", Conclusion: "failure"}}) {
				t.Fatalf("failed checks = %#v, want admin failure", result.Failed)
			}
		})
	}
}

func TestWaitForPostMergeCIWithoutRunsForMergeCommit(t *testing.T) {
	t.Parallel()

	pushHistory := githubtest.Run{Name: "CI", Event: "push", Conclusion: "success", HeadSHA: "older-sha"}
	dependabotUpdate := githubtest.Run{Name: "go_modules in /. - Update #1", Event: "dynamic", HeadSHA: "abc123"}

	tests := []struct {
		name        string
		runs        []githubtest.Run
		grace       time.Duration
		timeout     time.Duration
		require     bool
		wantErrIs   error
		wantMinWait time.Duration
	}{
		{name: "no push history still waits for grace", runs: []githubtest.Run{{Name: "Nightly", Event: "schedule", Conclusion: "success", HeadSHA: "older-sha"}}, grace: 20 * time.Millisecond, timeout: time.Hour, wantMinWait: 20 * time.Millisecond},
		{name: "no runs at all still waits for grace", grace: 20 * time.Millisecond, timeout: time.Hour, wantMinWait: 20 * time.Millisecond},
		{name: "push CI that never starts continues after grace", runs: []githubtest.Run{pushHistory}, grace: 20 * time.Millisecond, timeout: time.Hour, wantMinWait: 20 * time.Millisecond},
		{name: "push CI that never starts continues at timeout before grace", runs: []githubtest.Run{pushHistory}, grace: time.Hour, timeout: 20 * time.Millisecond, wantMinWait: 20 * time.Millisecond},
		{name: "managed dynamic runs are not waited on", runs: []githubtest.Run{pushHistory, dependabotUpdate}, grace: 20 * time.Millisecond, timeout: time.Hour, wantMinWait: 20 * time.Millisecond},
		{name: "required post-merge CI times out", runs: []githubtest.Run{pushHistory}, grace: time.Millisecond, timeout: 20 * time.Millisecond, require: true, wantErrIs: ErrPostMergeTimeout},
		{name: "required post-merge CI ignores missing push history", grace: time.Millisecond, timeout: 20 * time.Millisecond, require: true, wantErrIs: ErrPostMergeTimeout},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := githubWithRuns(tc.runs...)
			cfg := Config{PollInterval: time.Millisecond, PostMergeTimeout: tc.timeout, PostMergeGrace: tc.grace, RequirePostMergeCI: tc.require}
			log := slog.New(slog.NewTextHandler(io.Discard, nil))

			start := time.Now()
			err := waitForPostMergeCI(context.Background(), fake, testRepo, "main", "abc123", cfg, log, nopProgress{})
			elapsed := time.Since(start)

			if tc.wantErrIs != nil {
				if !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("error = %v, want %v", err, tc.wantErrIs)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if elapsed < tc.wantMinWait {
				t.Fatalf("returned after %s, want at least %s", elapsed, tc.wantMinWait)
			}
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

			fake := githubWithRuns(tc.runs...)
			fake.After(5*time.Millisecond, func() {
				fake.AddRun("main", githubtest.Run{Name: "CI", Event: "push", HeadSHA: "abc123", Conclusion: "failure", After: 5 * time.Millisecond})
			})
			cfg := testConfig()
			cfg.PostMergeTimeout = 5 * time.Second
			cfg.PostMergeGrace = time.Second
			err := waitForPostMergeCI(context.Background(), fake, testRepo, "main", "abc123", cfg, testLogger(), nopProgress{})
			if err == nil || !strings.Contains(err.Error(), `post-merge run "CI" failed`) {
				t.Fatalf("error = %v, want late push failure", err)
			}
		})
	}
}

func TestWaitForPostMergeCIIgnoresFailedManagedRuns(t *testing.T) {
	t.Parallel()

	fake := githubWithRuns(
		githubtest.Run{Name: "npm_and_yarn in /. - Update #7", Event: "dynamic", Conclusion: "failure", HeadSHA: "abc123"},
		githubtest.Run{Name: "CI", Event: "push", Conclusion: "success", HeadSHA: "abc123"},
	)
	cfg := Config{PollInterval: time.Millisecond, PostMergeTimeout: time.Second, PostMergeGrace: time.Second}
	if err := waitForPostMergeCI(context.Background(), fake, testRepo, "main", "abc123", cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nopProgress{}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
