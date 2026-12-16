package cmd

import (
	"io"

	"github.com/JakeTRogers/depflow/v3/internal/progress"
	"github.com/JakeTRogers/depflow/v3/internal/status"
)

// runReport prints what a run has to say while it works, above the progress bar that its Tracker
// draws. It is the executor.Progress of the run.
type runReport struct {
	progress.Tracker
	deps      commandDeps
	verbosity progress.Verbosity
	stderr    io.Writer
}

// Step prints a step in the processing of PR number with -v. The debug log has a record of it.
func (r *runReport) Step(number int, step string) {
	if r.verbosity == progress.Verbose {
		r.note(detail("#%d: %s", number, oneLine(step)))
	}
}

// Warn prints a warning, unless the debug log has a record of it.
func (r *runReport) Warn(warning string) {
	if r.verbosity < progress.Debug {
		r.note(r.deps.statusLine(r.stderr, status.Warning, "Warning: %s", oneLine(warning)))
	}
}

// note prints line to stderr. Like the log, it is no reason to fail a run when it can't be written.
func (r *runReport) note(line string) {
	_ = printLine(r.Above(r.stderr), line)
}
