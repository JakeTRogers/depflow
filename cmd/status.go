package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/JakeTRogers/depflow/v3/internal/progress"
	"github.com/JakeTRogers/depflow/v3/internal/status"
)

// printer prints to one of a command's output streams.
type printer struct {
	w io.Writer
	// colored reports whether status lines are in color.
	colored bool
	// lost, when set, takes the first error of a write, and the printer returns none: what it prints
	// is no reason to stop.
	lost *error
}

// printer returns the printer for stream, one of the command's output streams.
func (deps commandDeps) printer(stream io.Writer) printer {
	return printer{w: stream, colored: deps.showsColor(stream)}
}

// line prints text on a line of its own.
func (p printer) line(text string) error {
	err := printLine(p.w, text)
	if p.lost == nil {
		return err
	}
	if *p.lost == nil {
		*p.lost = err
	}
	return nil
}

// status prints the text that format and args make as a status line.
func (p printer) status(marker status.Marker, format string, args ...any) error {
	return p.line(p.statusLine(marker, format, args...))
}

// statusLine returns the text that format and args make as a status line. It sanitizes the text
// itself, since that has to happen before the escape sequences of the color go in.
func (p printer) statusLine(marker status.Marker, format string, args ...any) string {
	return marker.Line(sanitize(fmt.Sprintf(format, args...)), p.colored)
}

// above returns p printing above the progress bar that tracker draws, which it would otherwise break.
func (p printer) above(tracker progress.Tracker) printer {
	p.w = tracker.Above(p.w)
	return p
}

// printStatus prints a single status line to stream.
func (deps commandDeps) printStatus(stream io.Writer, marker status.Marker, format string, args ...any) error {
	return deps.printer(stream).status(marker, format, args...)
}

// showsColor reports whether status lines on stream are in color: when stream is a terminal, unless
// the environment says not to with NO_COLOR, or with a TERM that cannot. An empty NO_COLOR counts as
// not set, as no-color.org has it.
func (deps commandDeps) showsColor(stream io.Writer) bool {
	return deps.isTerminal != nil && deps.isTerminal(stream) && deps.env("NO_COLOR") == "" && deps.env("TERM") != "dumb"
}

// env reads an environment variable through deps.getenv.
func (deps commandDeps) env(name string) string {
	if deps.getenv == nil {
		return ""
	}
	return deps.getenv(name)
}

// reportError prints the error that ended a command.
func reportError(stderr printer, err error) {
	// The process exits next either way, so a failed write is not reported. Cobra ends its
	// suggestions for a mistyped command with a line break.
	_ = stderr.status(status.Failed, "Error: %s", strings.TrimRight(err.Error(), "\r\n"))
}
