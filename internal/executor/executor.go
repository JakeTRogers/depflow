package executor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/merge"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// Operator combines all GitHub operations needed by the executor.
type Operator interface {
	ViewPullRequest(ctx context.Context, repository repo.Repository, number int) (githubcli.PRDetail, error)
	ApprovePullRequest(ctx context.Context, repository repo.Repository, number int) error
	MergePullRequest(ctx context.Context, repository repo.Repository, number int, admin bool, method merge.Method, headSHA string) error
	CheckMergeAllowed(ctx context.Context, repository repo.Repository, number int, method merge.Method) error
	ReadMergeCapabilities(ctx context.Context, repository repo.Repository) (githubcli.MergeCapabilities, error)
	CommentOnPR(ctx context.Context, repository repo.Repository, number int, body string) (int64, error)
	ListCommentReactions(ctx context.Context, repository repo.Repository, commentID int64) ([]githubcli.Reaction, error)
	ListWorkflowRuns(ctx context.Context, repository repo.Repository, branch string) ([]githubcli.WorkflowRun, error)
	CompareBranches(ctx context.Context, repository repo.Repository, base string, head string) (githubcli.BranchComparison, error)
}

// Progress is told how a run is going, while it goes. Its texts can hold text from GitHub, such as
// the name of a check, as GitHub gave it.
type Progress interface {
	// SetStatus says what the run is doing now, for a progress indicator.
	SetStatus(status string)
	// Increment counts one more PR as done, for a progress indicator.
	Increment()
	// Step reports a step in the processing of PR number, such as "checks passed".
	Step(number int, step string)
	// Warn reports something the user may want to act on, though the run goes on.
	Warn(warning string)
}

type nopProgress struct{}

func (nopProgress) SetStatus(string) {}
func (nopProgress) Increment()       {}
func (nopProgress) Step(int, string) {}
func (nopProgress) Warn(string)      {}

// Config controls executor merge method, admin override, polling, and timeout behavior.
type Config struct {
	// MergeMethod is the merge method every PR merges with; the zero Method is an error.
	MergeMethod  merge.Method
	Admin        bool
	PollInterval time.Duration
	CheckTimeout time.Duration
	// CheckGrace is how long a PR with no reported checks, or a just-updated branch, is given
	// for GitHub to register checks before the reported state is trusted.
	CheckGrace time.Duration
	// RebaseAcknowledgementGrace is how long Dependabot is given to acknowledge a Dependabot rebase
	// request before the request counts as ignored. When it is zero, a request Dependabot has not
	// acknowledged by the first poll counts as ignored.
	RebaseAcknowledgementGrace time.Duration
	PostMergeDelay             time.Duration
	PostMergeTimeout           time.Duration
	// PostMergeGrace is how long to wait for a merge commit to start any workflow run before
	// continuing with a warning, unless RequirePostMergeCI is set.
	PostMergeGrace     time.Duration
	RequirePostMergeCI bool
	ShowChecks         bool
	ShowTiming         bool
	// SkipFailed sets aside a PR that fails for reasons of its own (see isPRLocalFailure) and
	// continues with the next one instead of stopping.
	SkipFailed bool
}

// isPRLocalFailure reports whether err concerns only the PR being processed, so SkipFailed may
// set it aside. Policy, permission, and API errors, and post-merge CI failures that leave the
// base branch broken, still stop the run.
func isPRLocalFailure(err error) bool {
	for _, target := range []error{ErrCheckFailed, ErrCheckTimeout, ErrDependabotRebaseIgnored, ErrDependabotRebaseTimeout, ErrBranchBehind, ErrHeadChanged, ErrMergeConflict} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

func executionFailure(number int, err error) error {
	return fmt.Errorf("execution failed for PR #%d: %w", number, errors.Join(ErrExecutionFailed, err))
}

// Run processes each PR in plan order: update -> wait CI -> merge -> wait post-merge CI.
// It stops on the first failure, unless cfg.SkipFailed sets the PR aside, and returns the results
// up to that point.
func Run(ctx context.Context, op Operator, plan planner.Plan, repository repo.Repository, cfg Config, log *slog.Logger, progress Progress) (*Result, error) {
	if cfg.MergeMethod.IsZero() {
		return &Result{}, merge.ErrNoMethod
	}
	if progress == nil {
		progress = nopProgress{}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	r := runner{op: op, repository: repository, cfg: cfg, log: log, progress: progress}
	result := &Result{}
	total := len(plan.Items)
	for i, item := range plan.Items {
		start := time.Now()
		log.Info("processing PR", "step", i+1, "total", total, "number", item.PR.Number, "title", item.PR.Title)

		o := r.process(ctx, item.PR.Number, i == total-1)
		progress.SetStatus(o.status)
		result.Processed = append(result.Processed, PRResult{Item: item, Outcome: o.outcome, Error: o.err, Duration: time.Since(start)})
		if o.outcome != OutcomeMerged && o.outcome != OutcomeMergedPostMergeCIFailed {
			// A merged PR was counted when it merged.
			progress.Increment()
		}

		if o.stop == nil {
			continue
		}
		if cfg.SkipFailed && o.outcome == OutcomeFailed && isPRLocalFailure(o.err) {
			log.Debug("setting PR aside after failure", "number", item.PR.Number, "error", o.err)
			continue
		}
		return result, o.stop
	}

	if failed := result.FailedPRs(); len(failed) > 0 {
		numbers := make([]string, 0, len(failed))
		for _, pr := range failed {
			numbers = append(numbers, fmt.Sprintf("#%d", pr.Item.PR.Number))
		}
		return result, fmt.Errorf("%d PR(s) set aside after failing: %s: %w", len(failed), strings.Join(numbers, ", "), ErrExecutionFailed)
	}
	return result, nil
}

// commits counts n commits, as in "1 commit" or "3 commits".
func commits(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return fmt.Sprintf("%d commits", n)
}

// runner processes the PRs of one Run.
type runner struct {
	op         Operator
	repository repo.Repository
	cfg        Config
	log        *slog.Logger
	progress   Progress
}

// prOutcome is what processing one PR came to: the outcome to record with the PR's error, the
// progress status that reports it, and the error that stops the run, if any.
type prOutcome struct {
	outcome Outcome
	err     error
	status  string
	stop    error
}

// failure is a PR that failed with err, stopping the run with stop unless it is set aside.
func failure(number int, err, stop error) prOutcome {
	return prOutcome{outcome: OutcomeFailed, err: err, status: fmt.Sprintf("Failed PR #%d", number), stop: stop}
}

// isContextError reports whether err comes from ctx being cancelled or reaching its deadline.
func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// process updates, verifies, and merges PR number, then waits for its post-merge CI unless it is
// the last PR of the plan.
func (r runner) process(ctx context.Context, number int, last bool) prOutcome {
	r.progress.SetStatus(fmt.Sprintf("Inspecting PR #%d", number))
	detail, err := r.op.ViewPullRequest(ctx, r.repository, number)
	if err != nil {
		return failure(number, err, fmt.Errorf("viewing PR #%d: %w", number, err))
	}
	if detail.State != "OPEN" {
		r.log.Info("PR closed during run", "number", number, "state", detail.State)
		return prOutcome{outcome: OutcomeClosedDuringRun, status: fmt.Sprintf("PR #%d closed during run", number)}
	}
	// Merge guards: this check and the one before approval repeat the merge preflight's policy
	// check for every PR, the first included, because permissions and merge-queue settings can
	// change during a run; neither duplicates the preflight. This one runs before any Dependabot
	// rebase is requested.
	if err := r.op.CheckMergeAllowed(ctx, r.repository, number, r.cfg.MergeMethod); err != nil {
		return failure(number, err, executionFailure(number, err))
	}

	r.progress.SetStatus(fmt.Sprintf("Checking branch state for PR #%d", number))
	comparison, err := r.op.CompareBranches(ctx, r.repository, detail.BaseRefName, detail.HeadRefName)
	if err != nil {
		return failure(number, err, fmt.Errorf("comparing branches for PR #%d: %w", number, err))
	}

	rebased := comparison.BehindBy > 0
	if rebased {
		r.log.Info("branch behind base, requesting Dependabot rebase", "number", number, "behind_by", comparison.BehindBy)
		r.progress.Step(number, fmt.Sprintf("branch is %s behind base, requesting a Dependabot rebase", commits(comparison.BehindBy)))
		r.progress.SetStatus(fmt.Sprintf("Requesting Dependabot rebase on PR #%d", number))
		commentID, err := r.op.CommentOnPR(ctx, r.repository, number, dependabotRebaseRequest)
		if err != nil {
			// CommentOnPR's error already names the PR.
			return failure(number, err, fmt.Errorf("requesting Dependabot rebase: %w", err))
		}
		// The wait's errors already name the PR.
		if err := r.waitForDependabotRebase(ctx, detail.BaseRefName, detail.HeadRefName, number, commentID); err != nil {
			return failure(number, err, err)
		}
	}

	cr, err := r.waitForChecks(ctx, number, rebased)
	if err != nil {
		if isContextError(err) {
			return failure(number, err, err)
		}
		return failure(number, err, executionFailure(number, err))
	}
	if len(cr.Failed) > 0 {
		r.log.Warn("admin override: continuing despite failed CI checks", "pr", number, "failed_checks", len(cr.Failed))
		names := make([]string, 0, len(cr.Failed))
		for _, f := range cr.Failed {
			r.log.Warn("admin override: bypassed failed check", "pr", number, "check", f.Name, "conclusion", f.Conclusion, "state", f.State)
			names = append(names, f.Name)
		}
		r.progress.Warn(fmt.Sprintf("merging #%d despite failed checks: %s", number, strings.Join(names, ", ")))
	}

	r.progress.SetStatus(fmt.Sprintf("Re-checking PR #%d before merge", number))
	detail, err = r.op.ViewPullRequest(ctx, r.repository, number)
	if err != nil {
		return failure(number, err, fmt.Errorf("re-checking PR #%d before merge: %w", number, err))
	}
	if cr.HeadSHA != "" && detail.HeadRefOid != cr.HeadSHA {
		headErr := fmt.Errorf("PR #%d: checks passed for %s but head is now %s: %w", number, cr.HeadSHA, detail.HeadRefOid, ErrHeadChanged)
		o := failure(number, headErr, executionFailure(number, headErr))
		o.status += ": head changed"
		return o
	}
	if detail.Mergeable == "CONFLICTING" {
		mergeErr := fmt.Errorf("PR #%d: %w", number, ErrMergeConflict)
		o := failure(number, mergeErr, executionFailure(number, mergeErr))
		o.status += ": merge conflict"
		return o
	}
	comparison, err = r.op.CompareBranches(ctx, r.repository, detail.BaseRefName, detail.HeadRefName)
	if err != nil {
		return failure(number, err, fmt.Errorf("final branch comparison for PR #%d: %w", number, err))
	}
	if comparison.BehindBy > 0 {
		behindErr := fmt.Errorf("PR #%d: branch %d commit(s) behind base just before merge: %w", number, comparison.BehindBy, ErrBranchBehind)
		return failure(number, behindErr, executionFailure(number, behindErr))
	}
	// The second merge guard: the CI wait above can last until cfg.CheckTimeout, so the merge
	// policy is checked again just before approval.
	if err := r.op.CheckMergeAllowed(ctx, r.repository, number, r.cfg.MergeMethod); err != nil {
		return failure(number, err, executionFailure(number, err))
	}

	r.progress.SetStatus(fmt.Sprintf("Approving PR #%d", number))
	if err := r.op.ApprovePullRequest(ctx, r.repository, number); err != nil {
		return failure(number, err, fmt.Errorf("approving PR #%d: %w", number, err))
	}
	r.progress.SetStatus(fmt.Sprintf("Merging PR #%d", number))
	if err := r.op.MergePullRequest(ctx, r.repository, number, r.cfg.Admin, r.cfg.MergeMethod, cr.HeadSHA); err != nil {
		return failure(number, err, fmt.Errorf("merging PR #%d: %w", number, err))
	}
	r.log.Info("PR merged", "number", number)
	r.progress.Step(number, "merged")
	r.progress.SetStatus(fmt.Sprintf("Merged PR #%d", number))
	// The PR counts as done once it merges, so the progress bar does not wait out its post-merge CI.
	r.progress.Increment()

	if last {
		r.log.Info("last PR in plan, skipping post-merge CI wait", "number", number)
		return prOutcome{outcome: OutcomeMerged, status: fmt.Sprintf("Merged PR #%d (last PR, skipping post-merge CI wait)", number)}
	}
	return r.confirmPostMerge(ctx, number, detail.BaseRefName)
}

// confirmPostMerge waits for the post-merge CI that merged PR number started on base.
func (r runner) confirmPostMerge(ctx context.Context, number int, base string) prOutcome {
	merged := prOutcome{outcome: OutcomeMerged, status: fmt.Sprintf("Merged PR #%d", number)}
	ciFailed := func(err error) prOutcome {
		return prOutcome{
			outcome: OutcomeMergedPostMergeCIFailed,
			err:     err,
			status:  fmt.Sprintf("Merged PR #%d, post-merge CI failed", number),
			stop:    executionFailure(number, err),
		}
	}

	if err := sleep(ctx, r.cfg.PostMergeDelay); err != nil {
		merged.stop = err
		return merged
	}
	r.progress.SetStatus(fmt.Sprintf("Confirming merge for PR #%d", number))
	mergedDetail, err := r.op.ViewPullRequest(ctx, r.repository, number)
	if err != nil {
		if isContextError(err) {
			merged.stop = err
			return merged
		}
		return ciFailed(fmt.Errorf("confirming merged PR #%d: %w", number, err))
	}
	mergeSHA := mergedDetail.MergeCommit.OID
	if mergeSHA == "" {
		return ciFailed(fmt.Errorf("confirming merged PR #%d: merge commit SHA is empty", number))
	}
	if err := r.waitForPostMergeCI(ctx, number, base, mergeSHA); err != nil {
		if isContextError(err) {
			merged.stop = err
			return merged
		}
		return ciFailed(fmt.Errorf("post-merge CI failed after PR #%d: %w", number, err))
	}
	return merged
}
