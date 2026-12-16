// Package executor runs the sequential Dependabot pull request execution flow.
package executor

import (
	"errors"
	"fmt"
)

var (
	// ErrExecutionFailed indicates executor.Run stopped after a PR processing failure.
	ErrExecutionFailed = errors.New("execution failed")
	// ErrCheckFailed indicates a PR CI check reached a terminal failure state.
	ErrCheckFailed = errors.New("CI check failed")
	// ErrCheckTimeout indicates waiting for PR CI checks exceeded the configured timeout.
	ErrCheckTimeout = errors.New("CI check timeout exceeded")
	// ErrHeadChanged indicates the PR head commit moved after its CI checks were verified.
	ErrHeadChanged = errors.New("head commit changed after CI checks passed")
	// ErrBranchBehind indicates the PR branch was still behind its base when it was about to merge.
	ErrBranchBehind = errors.New("branch behind base")
	// ErrMergeConflict indicates the PR cannot be merged because of conflicts.
	ErrMergeConflict = errors.New("merge conflict detected")
	// ErrPostMergeCIFailed indicates post-merge CI failed, or could not be found.
	ErrPostMergeCIFailed = errors.New("post-merge CI failed")
	// ErrPostMergeTimeout indicates waiting for post-merge CI exceeded the configured timeout.
	ErrPostMergeTimeout = errors.New("post-merge CI timeout exceeded")
)

// The Dependabot rebase errors begin with the proper noun Dependabot.
//
//nolint:staticcheck // ST1005 would lowercase the proper noun.
var (
	// ErrDependabotRebaseIgnored indicates Dependabot did not acknowledge a Dependabot rebase request
	// within the grace period, so it will not bring the PR branch up to date.
	ErrDependabotRebaseIgnored = errors.New("Dependabot ignored the Dependabot rebase request")
	// ErrDependabotRebaseTimeout indicates waiting for an acknowledged Dependabot rebase exceeded the
	// configured timeout.
	ErrDependabotRebaseTimeout = errors.New("Dependabot rebase timeout exceeded")
)

// prError is the failure of one PR, kept in parts: its text names the PR, for the log, and its
// reason doesn't, for a result, which names the PR already.
type prError struct {
	number int
	// detail is what went wrong, or empty when err says all there is to say.
	detail string
	// err is one of the errors above.
	err error
}

func (e *prError) Error() string {
	if e.detail == "" {
		return fmt.Sprintf("PR #%d: %v", e.number, e.err)
	}
	return fmt.Sprintf("PR #%d: %s: %v", e.number, e.detail, e.err)
}

func (e *prError) Unwrap() error {
	return e.err
}

func (e *prError) reason() string {
	if e.detail == "" {
		return e.err.Error()
	}
	return e.detail
}

// runError is what Run returns when a run stopped early or set PRs aside. Its text says only that,
// since the results say why each PR failed, but it wraps the error behind it.
type runError struct {
	text string
	err  error
}

func (e *runError) Error() string {
	return e.text
}

func (e *runError) Unwrap() error {
	return e.err
}
