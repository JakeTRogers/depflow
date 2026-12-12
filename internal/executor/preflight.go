package executor

import (
	"context"
	"errors"

	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/merge"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// PreflightResult is what a merge preflight found.
type PreflightResult struct {
	// Capabilities are the repository's merge capabilities, set once the repository is known to
	// enable the merge method.
	Capabilities *githubcli.MergeCapabilities
	// Warnings are the merge policy lookups a dry run could not complete, in the order they failed.
	Warnings []*PolicyLookupError
}

// PolicyLookupError is a merge policy lookup that failed: the read of the repository's merge
// capabilities when PR is zero, otherwise the lookup of PR's merge policy. Its message is Err's.
type PolicyLookupError struct {
	PR  int
	Err error
}

// IsCapabilityRead reports whether err is the failed read of the repository's merge capabilities,
// rather than the failed lookup of a PR's merge policy.
func (err *PolicyLookupError) IsCapabilityRead() bool {
	return err.PR == 0
}

func (err *PolicyLookupError) Error() string {
	return err.Err.Error()
}

func (err *PolicyLookupError) Unwrap() error {
	return err.Err
}

// Preflight is the merge preflight: before any PR in plan is modified, it checks that the merge
// policy allows method, first for the repository, then for every planned PR in plan order. It
// prints nothing; it returns what it found and the error that blocks the run.
//
// A merge policy that refuses method, because the repository disables it or a merge queue manages
// a PR's base branch, always blocks the run, as does cancellation. Without dryRun, so does every
// failed lookup. A dry run instead returns failed lookups as warnings: after a failed read of the
// repository's merge capabilities it checks no PR, and after a failed PR lookup it checks the next.
func Preflight(ctx context.Context, op Operator, plan planner.Plan, repository repo.Repository, method merge.Method, dryRun bool) (PreflightResult, error) {
	var result PreflightResult
	if method.IsZero() {
		return result, merge.ErrNoMethod
	}
	caps, err := op.ReadMergeCapabilities(ctx, repository)
	if err != nil {
		blocking := result.failLookup(&PolicyLookupError{Err: err}, dryRun)
		return result, blocking
	}
	if err := caps.Require(method); err != nil {
		return result, err
	}
	result.Capabilities = &caps
	for _, item := range plan.Items {
		err := op.CheckMergeAllowed(ctx, repository, item.PR.Number, method)
		if err == nil {
			continue
		}
		if isPolicyRefusal(err) {
			return result, err
		}
		if err := result.failLookup(&PolicyLookupError{PR: item.PR.Number, Err: err}, dryRun); err != nil {
			return result, err
		}
	}
	return result, nil
}

// failLookup applies the dry-run rule to a failed merge policy lookup: it returns lookup as the
// error that blocks the run, unless dryRun is set and the lookup was not cancelled, in which case
// it keeps lookup as a warning and returns nil.
func (result *PreflightResult) failLookup(lookup *PolicyLookupError, dryRun bool) error {
	if !dryRun || errors.Is(lookup, context.Canceled) {
		return lookup
	}
	result.Warnings = append(result.Warnings, lookup)
	return nil
}

// isPolicyRefusal reports whether err is a merge policy that refuses the merge, rather than one
// that could not be looked up.
func isPolicyRefusal(err error) bool {
	_, disabled := errors.AsType[*githubcli.MethodNotAllowedError](err)
	return disabled || errors.Is(err, githubcli.ErrMergeQueueUnsupported)
}
