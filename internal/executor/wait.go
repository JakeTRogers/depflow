package executor

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/JakeTRogers/depflow/internal/githubcli"
	"github.com/JakeTRogers/depflow/internal/terminal"
)

type checkFailure struct {
	Name       string
	State      string
	Conclusion string
}

type checkResult struct {
	Failed []checkFailure
	// HeadSHA is the head commit whose checks were verified.
	HeadSHA string
}

func isTerminalFailureConclusion(conclusion string) bool {
	switch conclusion {
	case "failure", "cancelled", "timed_out", "action_required", "startup_failure", "stale":
		return true
	default:
		return false
	}
}

func stopTimer(timer *time.Timer) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
}

func resetTimer(timer *time.Timer, delay time.Duration) {
	stopTimer(timer)
	timer.Reset(delay)
}

// sleep waits for delay to pass, or returns ctx's error if ctx is done first.
func sleep(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer stopTimer(timer)

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// waitStatus builds a progress status line, optionally appending elapsed time and a detail suffix.
func waitStatus(base string, cfg Config, start time.Time, detail string) string {
	status := base
	if cfg.ShowTiming {
		status = fmt.Sprintf("%s [%s elapsed]", status, time.Since(start).Round(time.Second))
	}
	if cfg.ShowChecks && detail != "" {
		status = fmt.Sprintf("%s — %s", status, detail)
	}
	return status
}

// summarizeChecks renders a compact pending/failed breakdown of a PR's status checks.
func summarizeChecks(checks []githubcli.StatusCheck) string {
	var pending, failed []string
	passed := 0
	for _, c := range checks {
		name := c.Name
		if name == "" {
			name = c.Context
		}
		name = terminal.Sanitize(name)
		conclusion := strings.ToLower(c.Conclusion)
		state := strings.ToLower(c.State)

		switch {
		case isTerminalFailureConclusion(conclusion) || state == "failure" || state == "error":
			failed = append(failed, name)
		case conclusion == "success" || conclusion == "neutral" || conclusion == "skipped" || state == "success":
			passed++
		default:
			pending = append(pending, name)
		}
	}

	summary := fmt.Sprintf("%d/%d checks complete", passed+len(failed), len(checks))
	if len(pending) > 0 {
		summary += fmt.Sprintf(", pending: %s", strings.Join(pending, ", "))
	}
	if len(failed) > 0 {
		summary += fmt.Sprintf(", failed: %s", strings.Join(failed, ", "))
	}
	return summary
}

// waitForChecks polls ViewPullRequest until all status checks pass, a non-admin failure is observed,
// admin-mode checks settle with failures, or the wait times out.
//
// GitHub registers checks for a new head commit asynchronously, so an empty check list is only
// treated as "no CI configured" once cfg.CheckGrace has elapsed since observing that head.
// After a branch update, including a head change observed while polling, passing checks are not
// trusted before the grace period either, so checks that register late are not skipped.
func (r runner) waitForChecks(ctx context.Context, number int, freshCommit bool) (checkResult, error) {
	start := time.Now()
	r.progress.SetStatus(waitStatus(fmt.Sprintf("Waiting for CI on PR #%d", number), r.cfg, start, ""))

	parentCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, r.cfg.CheckTimeout)
	defer cancel()

	timer := time.NewTimer(0)
	stopTimer(timer)
	defer stopTimer(timer)

	var headSHA string
	var graceStart time.Time
	for {
		detail, err := r.op.ViewPullRequest(ctx, r.repository, number)
		if err != nil {
			if parentErr := parentCtx.Err(); parentErr != nil {
				return checkResult{}, parentErr
			}
			if ctx.Err() != nil {
				return checkResult{}, fmt.Errorf("PR #%d: %w", number, ErrCheckTimeout)
			}
			return checkResult{}, fmt.Errorf("polling checks for PR #%d: %w", number, err)
		}

		if graceStart.IsZero() || detail.HeadRefOid != headSHA {
			if !graceStart.IsZero() {
				freshCommit = true
			}
			headSHA = detail.HeadRefOid
			graceStart = time.Now()
		}
		graceElapsed := time.Since(graceStart) >= r.cfg.CheckGrace
		checks := detail.StatusCheckRollup
		summary := "no checks reported yet"
		if len(checks) == 0 {
			if graceElapsed {
				r.log.Info("no CI checks reported, proceeding", "number", number)
				return checkResult{HeadSHA: detail.HeadRefOid}, nil
			}
		} else {
			allTerminal := true
			result := checkResult{HeadSHA: detail.HeadRefOid}
			for _, c := range checks {
				conclusion := strings.ToLower(c.Conclusion)
				state := strings.ToLower(c.State)

				if isTerminalFailureConclusion(conclusion) || state == "failure" || state == "error" {
					name := c.Name
					if name == "" {
						name = c.Context
					}

					failure := checkFailure{
						Name:       name,
						State:      state,
						Conclusion: conclusion,
					}
					if !r.cfg.Admin {
						result.Failed = []checkFailure{failure}
						return result, fmt.Errorf("check %q failed for PR #%d: %w", failure.Name, number, ErrCheckFailed)
					}

					result.Failed = append(result.Failed, failure)
					continue
				}

				if conclusion != "success" && conclusion != "neutral" && conclusion != "skipped" && state != "success" {
					allTerminal = false
				}
			}

			if allTerminal && (graceElapsed || !freshCommit) {
				if len(result.Failed) == 0 {
					r.log.Info("all checks passed", "number", number)
				}
				return result, nil
			}
			summary = summarizeChecks(checks)
		}

		r.progress.SetStatus(waitStatus(fmt.Sprintf("Waiting for CI on PR #%d", number), r.cfg, start, summary))
		r.log.Debug("checks still pending, waiting", "number", number, "interval", r.cfg.PollInterval)
		resetTimer(timer, r.cfg.PollInterval)

		select {
		case <-parentCtx.Done():
			return checkResult{}, parentCtx.Err()
		case <-ctx.Done():
			return checkResult{}, fmt.Errorf("PR #%d: %w", number, ErrCheckTimeout)
		case <-timer.C:
		}
	}
}

// isManagedRun reports whether a workflow run is GitHub-managed rather than the repository's own
// CI. Dynamic runs include Dependabot's update jobs, which a merge to the base branch triggers
// and which can fail for reasons unrelated to the merged change.
func isManagedRun(run githubcli.WorkflowRun) bool {
	return strings.EqualFold(run.Event, "dynamic")
}

// waitForPostMergeCI polls ListWorkflowRuns on the base branch until all runs for the merge commit
// complete. GitHub-managed dynamic runs are ignored.
//
// Unless cfg.RequirePostMergeCI is set, a merge commit that starts no runs is not treated as a
// failure: the wait ends with a warning after cfg.PostMergeGrace (or the timeout, if sooner),
// since path filters can legitimately skip every workflow. Recent run history cannot establish
// that the branch has no push-triggered workflows.
func (r runner) waitForPostMergeCI(ctx context.Context, branch string, mergeSHA string) error {
	start := time.Now()
	r.progress.SetStatus(waitStatus(fmt.Sprintf("Waiting for post-merge CI on %s", branch), r.cfg, start, ""))

	parentCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, r.cfg.PostMergeTimeout)
	defer cancel()

	timer := time.NewTimer(0)
	stopTimer(timer)
	defer stopTimer(timer)

	sawRun := false
	noRunsStarted := func() error {
		r.log.Warn("no post-merge workflow runs started for merge commit; continuing", "branch", branch, "merge", mergeSHA, "waited", time.Since(start).Round(time.Second))
		return nil
	}
	timeout := func() error {
		if !sawRun && !r.cfg.RequirePostMergeCI {
			return noRunsStarted()
		}
		return fmt.Errorf("post-merge CI timeout for branch %s merge %s: %w", branch, mergeSHA, ErrPostMergeTimeout)
	}

	for {
		runs, err := r.op.ListWorkflowRuns(ctx, r.repository, branch)
		if err != nil {
			if parentErr := parentCtx.Err(); parentErr != nil {
				return parentErr
			}
			if ctx.Err() != nil {
				return timeout()
			}
			return fmt.Errorf("listing workflow runs for branch %s: %w", branch, err)
		}

		var relevant []struct {
			name       string
			status     string
			conclusion string
		}
		for _, run := range runs {
			if run.HeadSHA == mergeSHA && !isManagedRun(run) {
				relevant = append(relevant, struct {
					name       string
					status     string
					conclusion string
				}{terminal.Sanitize(run.Name), strings.ToLower(run.Status), strings.ToLower(run.Conclusion)})
			}
		}

		if len(relevant) == 0 && !sawRun && !r.cfg.RequirePostMergeCI {
			if time.Since(start) >= r.cfg.PostMergeGrace {
				return noRunsStarted()
			}
		}

		if len(relevant) == 0 {
			r.progress.SetStatus(waitStatus(fmt.Sprintf("Waiting for post-merge CI on %s", branch), r.cfg, start, "no workflow runs detected yet"))
			r.log.Debug("no post-merge runs detected yet, waiting", "branch", branch)
			resetTimer(timer, r.cfg.PollInterval)
			select {
			case <-parentCtx.Done():
				return parentCtx.Err()
			case <-ctx.Done():
				return timeout()
			case <-timer.C:
				continue
			}
		}
		sawRun = true

		for _, run := range relevant {
			if run.status == "completed" && isTerminalFailureConclusion(run.conclusion) {
				return fmt.Errorf("post-merge run %q failed on branch %s", run.name, branch)
			}
		}

		allCompleted := true
		for _, run := range relevant {
			if run.status != "completed" {
				allCompleted = false
				break
			}
		}

		if allCompleted {
			r.log.Info("post-merge CI passed", "branch", branch)
			return nil
		}

		var pending []string
		for _, run := range relevant {
			if run.status != "completed" {
				pending = append(pending, fmt.Sprintf("%s (%s)", run.name, run.status))
			}
		}
		detail := fmt.Sprintf("%d/%d runs complete", len(relevant)-len(pending), len(relevant))
		if len(pending) > 0 {
			detail += ", pending: " + strings.Join(pending, ", ")
		}
		r.progress.SetStatus(waitStatus(fmt.Sprintf("Waiting for post-merge CI on %s", branch), r.cfg, start, detail))

		r.log.Debug("post-merge CI still running, waiting", "branch", branch)
		resetTimer(timer, r.cfg.PollInterval)

		select {
		case <-parentCtx.Done():
			return parentCtx.Err()
		case <-ctx.Done():
			return timeout()
		case <-timer.C:
		}
	}
}

// waitForBranchUpdate polls CompareBranches until the PR branch is no longer behind its base.
func (r runner) waitForBranchUpdate(ctx context.Context, base string, head string, number int) error {
	start := time.Now()
	r.progress.SetStatus(waitStatus(fmt.Sprintf("Waiting for branch update on PR #%d", number), r.cfg, start, ""))

	parentCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, r.cfg.CheckTimeout)
	defer cancel()

	timer := time.NewTimer(0)
	stopTimer(timer)
	defer stopTimer(timer)

	for {
		comparison, err := r.op.CompareBranches(ctx, r.repository, base, head)
		if err != nil {
			if parentErr := parentCtx.Err(); parentErr != nil {
				return parentErr
			}
			if ctx.Err() != nil {
				return fmt.Errorf("PR #%d: timed out waiting for branch update: %w", number, ErrBranchUpdateTimeout)
			}
			return fmt.Errorf("polling branch status for PR #%d: %w", number, err)
		}

		if comparison.BehindBy == 0 {
			r.log.Info("branch up to date", "number", number)
			return nil
		}

		r.progress.SetStatus(waitStatus(fmt.Sprintf("Waiting for branch update on PR #%d", number), r.cfg, start, fmt.Sprintf("behind by %d commit(s)", comparison.BehindBy)))
		r.log.Debug("branch still behind, waiting for update", "number", number, "behind_by", comparison.BehindBy)
		resetTimer(timer, r.cfg.PollInterval)

		select {
		case <-parentCtx.Done():
			return parentCtx.Err()
		case <-ctx.Done():
			return fmt.Errorf("PR #%d: timed out waiting for branch update: %w", number, ErrBranchUpdateTimeout)
		case <-timer.C:
		}
	}
}
