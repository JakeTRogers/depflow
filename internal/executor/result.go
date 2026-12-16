package executor

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
)

// Outcome is what happened to a PR the run reached. The values match the glossary's outcome terms.
type Outcome string

const (
	// OutcomeMerged is a PR that merged, and whose post-merge CI passed or was not waited for.
	OutcomeMerged Outcome = "merged"
	// OutcomeClosedDuringRun is a PR that was no longer open when the run reached it. It is not a
	// failure.
	OutcomeClosedDuringRun Outcome = "closed during run"
	// OutcomeFailed is a PR that failed before merging: the PR that stopped the run, or one that
	// SkipFailed set aside.
	OutcomeFailed Outcome = "failed"
	// OutcomeMergedPostMergeCIFailed is a PR that merged, but whose post-merge CI then failed.
	OutcomeMergedPostMergeCIFailed Outcome = "merged, post-merge CI failed"
)

// PRResult tracks the outcome for a single PR.
type PRResult struct {
	Item     planner.PlannedPR
	Outcome  Outcome
	Error    error
	Duration time.Duration
}

// Reason says why the PR failed, or its post-merge CI did, and is empty when neither did. Where a
// GitHub call failed, it says which. It is for a line that names the PR already, so it doesn't,
// unless gh itself did.
func (r PRResult) Reason() string {
	if r.Error == nil {
		return ""
	}
	if errors.Is(r.Error, context.Canceled) {
		return "interrupted"
	}
	if failure, ok := errors.AsType[*prError](r.Error); ok {
		return failure.reason()
	}
	return githubcli.Reason(r.Error)
}

// Result is the overall execution outcome.
type Result struct {
	Processed []PRResult
}

// Merged returns the PRs that merged and whose post-merge CI did not fail.
func (r *Result) Merged() []PRResult {
	return r.with(OutcomeMerged)
}

// Failed returns the first PR that failed before merging, if any. Without SkipFailed it is the PR
// that stopped the run, unless the run stopped on a PR whose post-merge CI failed.
func (r *Result) Failed() *PRResult {
	if failed := r.FailedPRs(); len(failed) > 0 {
		return &failed[0]
	}
	return nil
}

// FailedPRs returns every PR that failed before merging, in processing order.
func (r *Result) FailedPRs() []PRResult {
	return r.with(OutcomeFailed)
}

// MergedPostMergeCIFailed returns the PRs that merged but whose post-merge CI then failed.
func (r *Result) MergedPostMergeCIFailed() []PRResult {
	return r.with(OutcomeMergedPostMergeCIFailed)
}

// ClosedDuringRun returns the PRs that were no longer open when the run reached them.
func (r *Result) ClosedDuringRun() []PRResult {
	return r.with(OutcomeClosedDuringRun)
}

func (r *Result) with(outcomes ...Outcome) []PRResult {
	var matching []PRResult
	for _, pr := range r.Processed {
		if slices.Contains(outcomes, pr.Outcome) {
			matching = append(matching, pr)
		}
	}
	return matching
}

// Remaining returns, in plan order, the PRs of plan a rerun should still process: those that
// failed before merging (setAside, including the PR that stopped the run) and those the run never
// reached (notAttempted). A PR that merged and then failed post-merge CI is in neither list.
func (r *Result) Remaining(plan planner.Plan) (setAside, notAttempted []planner.PlannedPR) {
	outcomes := make(map[int]Outcome)
	if r != nil {
		for _, pr := range r.Processed {
			outcomes[pr.Item.PR.Number] = pr.Outcome
		}
	}
	for _, item := range plan.Items {
		outcome, reached := outcomes[item.PR.Number]
		switch {
		case !reached:
			notAttempted = append(notAttempted, item)
		case outcome == OutcomeFailed:
			setAside = append(setAside, item)
		}
	}
	return setAside, notAttempted
}
