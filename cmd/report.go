package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/executor"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
	"github.com/JakeTRogers/depflow/v3/internal/progress"
	"github.com/JakeTRogers/depflow/v3/internal/status"
)

// runReport prints what a run has to say while it works, above the progress bar that its Tracker
// draws. It is the executor.Progress of the run. Like the log, it drops a step or a warning that it
// can't write, which is no reason to fail the run.
type runReport struct {
	progress.Tracker
	verbosity  progress.Verbosity
	showTiming bool
	stdout     printer
	stderr     printer
	// err is the first error from writing a result, which is no reason to stop the run.
	err error
}

// Step prints a step in the processing of PR number with -v. The debug log has a record of it.
func (r *runReport) Step(number int, step string) {
	if r.verbosity == progress.Verbose {
		_ = r.stderr.line(detail("#%d: %s", number, oneLine(step)))
	}
}

// Warn prints a warning, unless the debug log has a record of it.
func (r *runReport) Warn(warning string) {
	if r.verbosity < progress.Debug {
		_ = r.stderr.status(status.Warning, "Warning: %s", oneLine(warning))
	}
}

// Finished prints the result of a PR.
func (r *runReport) Finished(result executor.PRResult) {
	marker, text := describeResult(result, r.showTiming)
	if err := r.stdout.status(marker, "%s", text); err != nil && r.err == nil {
		r.err = err
	}
}

// describeResult returns the result line of a PR, and its marker.
func describeResult(result executor.PRResult, showTiming bool) (status.Marker, string) {
	text := fmt.Sprintf("#%d %s", result.Item.PR.Number, oneLine(result.Item.PR.Title))
	if showTiming {
		text += fmt.Sprintf(" (%s)", result.Duration.Round(time.Second))
	}
	switch result.Outcome {
	case executor.OutcomeMerged:
		return status.Merged, text
	case executor.OutcomeClosedDuringRun:
		return status.LeftOut, text + ": closed during run"
	case executor.OutcomeMergedPostMergeCIFailed:
		return status.Failed, text + ": merged, but post-merge CI failed: " + oneLine(result.Reason())
	default:
		return status.Failed, text + ": " + oneLine(result.Reason())
	}
}

// writeSummary prints the totals of a run on one line, with a blank line before it.
func writeSummary(out printer, result *executor.Result, notAttempted []planner.PlannedPR) error {
	totals := []string{fmt.Sprintf("%d merged", len(result.Merged()))}
	add := func(numbers []int, what string) {
		if len(numbers) > 0 {
			totals = append(totals, fmt.Sprintf("%d %s (%s)", len(numbers), what, formatPRNumbers(numbers)))
		}
	}
	processed := func(pr executor.PRResult) int { return pr.Item.PR.Number }
	add(prNumbers(result.MergedPostMergeCIFailed(), processed), "merged but post-merge CI failed")
	add(prNumbers(result.FailedPRs(), processed), "failed")
	add(prNumbers(result.ClosedDuringRun(), processed), "closed during run")
	add(plannedNumbers(notAttempted), "not attempted")

	if err := out.line(""); err != nil {
		return err
	}
	return out.status(status.Summary, "Summary: %s", strings.Join(totals, ", "))
}
