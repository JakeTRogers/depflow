package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/JakeTRogers/depflow/v3/internal/status"
)

// printStatus writes a status line to w.
func (deps commandDeps) printStatus(w io.Writer, marker status.Marker, format string, args ...any) error {
	return printLine(w, deps.statusLine(w, marker, format, args...))
}

// statusLine returns the text that format and args make as a status line for stream: after marker
// and, where stream shows color, in marker's color. It sanitizes the text itself, since it has to
// happen before the escape sequences of the color go in.
func (deps commandDeps) statusLine(stream io.Writer, marker status.Marker, format string, args ...any) string {
	return marker.Line(sanitize(fmt.Sprintf(format, args...)), deps.showsColor(stream))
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
func reportError(deps commandDeps, w io.Writer, err error) {
	// The process exits next either way, so a failed write is not reported. Cobra ends its
	// suggestions for a mistyped command with a line break.
	_ = deps.printStatus(w, status.Failed, "Error: %s", strings.TrimRight(err.Error(), "\r\n"))
}
