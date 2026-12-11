package executor

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
	"github.com/JakeTRogers/depflow/v3/internal/merge"
)

// policyCalls lists the merge policy calls fake received, in order.
func policyCalls(fake *githubtest.GitHub) string {
	return fmt.Sprint(fake.Calls(githubtest.OpReadCapabilities, githubtest.OpCheckMergeAllowed))
}

func TestPreflightAllowsAMethodTheRepositoryAndEveryPREnable(t *testing.T) {
	t.Parallel()
	for _, dryRun := range []bool{false, true} {
		fake := newGitHub()
		squash := merge.MustParseMethod("squash")

		result, err := Preflight(t.Context(), fake, planOf(1, 2), testRepo, squash, dryRun)
		if err != nil || len(result.Warnings) != 0 {
			t.Fatalf("dryRun=%v: Preflight() = %+v, %v; want no warnings or error", dryRun, result, err)
		}
		if result.Capabilities == nil || !result.Capabilities.Repo.Same(testRepo) || fmt.Sprint(result.Capabilities.Methods) != "[merge squash rebase]" {
			t.Fatalf("dryRun=%v: capabilities = %+v, want every method enabled for %s", dryRun, result.Capabilities, testRepo)
		}
		if got := policyCalls(fake); got != "[read-capabilities check-merge-allowed #1 check-merge-allowed #2]" {
			t.Fatalf("dryRun=%v: policy calls = %s", dryRun, got)
		}
		for _, call := range fake.Calls() {
			if !call.Repo.Same(testRepo) || call.Op == githubtest.OpCheckMergeAllowed && call.Method != squash {
				t.Fatalf("dryRun=%v: call %+v, want %s with squash", dryRun, call, testRepo)
			}
		}
	}
}

func TestPreflightStopsOnAMethodTheRepositoryDisables(t *testing.T) {
	t.Parallel()
	for _, dryRun := range []bool{false, true} {
		fake := newGitHub()
		fake.SetCapabilities(githubcli.MergeCapabilities{Repo: testRepo, Methods: []merge.Method{merge.MustParseMethod("squash")}})

		result, err := Preflight(t.Context(), fake, planOf(1, 2), testRepo, merge.MustParseMethod("merge"), dryRun)
		conflict, ok := errors.AsType[*githubcli.MethodNotAllowedError](err)
		if !ok || conflict.Method != merge.MustParseMethod("merge") || fmt.Sprint(conflict.Capabilities.Methods) != "[squash]" {
			t.Fatalf("dryRun=%v: error = %v, want merge disabled with squash enabled", dryRun, err)
		}
		if result.Capabilities != nil || len(result.Warnings) != 0 {
			t.Fatalf("dryRun=%v: result = %+v, want no capabilities or warnings", dryRun, result)
		}
		if got := policyCalls(fake); got != "[read-capabilities]" {
			t.Fatalf("dryRun=%v: policy calls = %s, want no PR checked", dryRun, got)
		}
	}
}

func TestPreflightStopsOnAMergeQueueBranch(t *testing.T) {
	t.Parallel()
	for _, dryRun := range []bool{false, true} {
		fake := newGitHub()
		fake.Fail(githubtest.OpCheckMergeAllowed, 2, fmt.Errorf("PR #2 targets a merge-queue-enabled branch: %w", githubcli.ErrMergeQueueUnsupported))

		result, err := Preflight(t.Context(), fake, planOf(1, 2, 3), testRepo, merge.MustParseMethod("merge"), dryRun)
		if !errors.Is(err, githubcli.ErrMergeQueueUnsupported) {
			t.Fatalf("dryRun=%v: error = %v, want %v", dryRun, err, githubcli.ErrMergeQueueUnsupported)
		}
		if _, isLookup := errors.AsType[*PolicyLookupError](err); isLookup {
			t.Fatalf("dryRun=%v: error = %#v, want a policy refusal, not a failed lookup", dryRun, err)
		}
		if result.Capabilities == nil || len(result.Warnings) != 0 {
			t.Fatalf("dryRun=%v: result = %+v, want the repository's capabilities and no warnings", dryRun, result)
		}
		if got := policyCalls(fake); got != "[read-capabilities check-merge-allowed #1 check-merge-allowed #2]" {
			t.Fatalf("dryRun=%v: policy calls = %s, want the checks to stop at #2", dryRun, got)
		}
	}
}

func TestPreflightCapabilityReadFailure(t *testing.T) {
	t.Parallel()
	for _, dryRun := range []bool{false, true} {
		fake := newGitHub()
		offline := errors.New("offline")
		fake.Fail(githubtest.OpReadCapabilities, 0, offline)

		result, err := Preflight(t.Context(), fake, planOf(1, 2), testRepo, merge.MustParseMethod("merge"), dryRun)
		failed := err
		if dryRun {
			// A dry run reports the failed read and checks no PR.
			if err != nil || len(result.Warnings) != 1 {
				t.Fatalf("dryRun: Preflight() = %+v, %v; want one warning and no error", result, err)
			}
			failed = result.Warnings[0]
		} else if len(result.Warnings) != 0 {
			t.Fatalf("warnings = %v, want none without a dry run", result.Warnings)
		}
		lookup, ok := errors.AsType[*PolicyLookupError](failed)
		if !ok || !lookup.IsCapabilityRead() || lookup.PR != 0 || !errors.Is(lookup, offline) || lookup.Error() != "offline" {
			t.Fatalf("dryRun=%v: failure = %#v, want the failed capability read", dryRun, failed)
		}
		if result.Capabilities != nil {
			t.Fatalf("dryRun=%v: capabilities = %+v, want none", dryRun, result.Capabilities)
		}
		if got := policyCalls(fake); got != "[read-capabilities]" {
			t.Fatalf("dryRun=%v: policy calls = %s, want no PR checked", dryRun, got)
		}
	}
}

func TestPreflightPolicyLookupFailure(t *testing.T) {
	t.Parallel()
	denied := errors.New("permission denied")
	timedOut := errors.New("timed out")

	t.Run("stops the run", func(t *testing.T) {
		t.Parallel()
		fake := newGitHub()
		fake.Fail(githubtest.OpCheckMergeAllowed, 1, denied)

		result, err := Preflight(t.Context(), fake, planOf(1, 2), testRepo, merge.MustParseMethod("merge"), false)
		lookup, ok := errors.AsType[*PolicyLookupError](err)
		if !ok || lookup.IsCapabilityRead() || lookup.PR != 1 || !errors.Is(err, denied) {
			t.Fatalf("error = %#v, want the failed lookup for #1", err)
		}
		if result.Capabilities == nil || len(result.Warnings) != 0 {
			t.Fatalf("result = %+v, want the repository's capabilities and no warnings", result)
		}
		if got := policyCalls(fake); got != "[read-capabilities check-merge-allowed #1]" {
			t.Fatalf("policy calls = %s, want the checks to stop at #1", got)
		}
	})

	t.Run("dry run warns and checks the rest", func(t *testing.T) {
		t.Parallel()
		fake := newGitHub()
		fake.Fail(githubtest.OpCheckMergeAllowed, 1, denied)
		fake.Fail(githubtest.OpCheckMergeAllowed, 3, timedOut)

		result, err := Preflight(t.Context(), fake, planOf(1, 2, 3), testRepo, merge.MustParseMethod("merge"), true)
		if err != nil || result.Capabilities == nil {
			t.Fatalf("Preflight() = %+v, %v; want the repository's capabilities and no error", result, err)
		}
		if len(result.Warnings) != 2 || result.Warnings[0].IsCapabilityRead() || result.Warnings[0].PR != 1 || !errors.Is(result.Warnings[0], denied) || result.Warnings[1].PR != 3 || !errors.Is(result.Warnings[1], timedOut) {
			t.Fatalf("warnings = %v, want #1 denied then #3 timed out", result.Warnings)
		}
		if got := policyCalls(fake); got != "[read-capabilities check-merge-allowed #1 check-merge-allowed #2 check-merge-allowed #3]" {
			t.Fatalf("policy calls = %s, want every PR checked", got)
		}
	})
}

func TestPreflightCancellationIsFatal(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		// hang is the call the run is cancelled during.
		hang      githubtest.Op
		wantCalls string
	}{
		{"capability read", githubtest.OpReadCapabilities, "[read-capabilities]"},
		{"policy lookup", githubtest.OpCheckMergeAllowed, "[read-capabilities check-merge-allowed #1]"},
	} {
		for _, dryRun := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dryRun=%v", test.name, dryRun), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					fake := newGitHub()
					fake.Hang(test.hang)
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					time.AfterFunc(time.Second, cancel)

					result, err := Preflight(ctx, fake, planOf(1, 2), testRepo, merge.MustParseMethod("merge"), dryRun)
					if !errors.Is(err, context.Canceled) || len(result.Warnings) != 0 {
						t.Fatalf("Preflight() = %+v, %v; want %v and no warnings", result, err, context.Canceled)
					}
					if got := policyCalls(fake); got != test.wantCalls {
						t.Fatalf("policy calls = %s, want %s", got, test.wantCalls)
					}
				})
			})
		}
	}
}

func TestPreflightNeedsAMergeMethod(t *testing.T) {
	t.Parallel()
	fake := newGitHub()
	_, err := Preflight(t.Context(), fake, planOf(1), testRepo, merge.Method{}, true)
	if !errors.Is(err, merge.ErrNoMethod) || err.Error() != "no merge method given" {
		t.Fatalf("Preflight error = %v, want %v", err, merge.ErrNoMethod)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Fatalf("calls = %v, want none for the zero merge method", calls)
	}
}
