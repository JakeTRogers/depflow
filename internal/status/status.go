// Package status renders status lines: the lines of output that say what a command did, will do or
// left out. Each starts with a Marker, an emoji that says which kind of line it is, and takes that
// Marker's color.
package status

import (
	"fmt"
	"strings"
)

// Marker is what a kind of status line looks like.
type Marker struct {
	// symbol is what the line starts with, two columns wide.
	symbol string
	color  color
}

// color is one of the terminal's own ANSI colors, as the number that selects it as the text color.
// The terminal's theme says what it looks like.
type color int

const (
	red    color = 31
	green  color = 32
	yellow color = 33
	blue   color = 34
)

// The table of Markers. Each is declared here once, with its symbol and its color, and the variable
// it is assigned to is how a command names it.
var (
	// Merged: a PR merged.
	Merged = Marker{"✅", green}
	// PlanWritten: a plan file was written, a resume plan included.
	PlanWritten = Marker{"📝", green}
	// Configured: the saved preferences changed.
	Configured = Marker{"🔧", green}

	// Deferred: PRs were left for a later run because of --limit.
	Deferred = Marker{"⏳", yellow}
	// LeftOut: PRs were left out, one was closed during the run, or there was nothing to do.
	LeftOut = Marker{"⚪", yellow}
	// Warning: something the user may want to act on, though the command goes on.
	Warning = Marker{"⚠️", yellow}

	// Failed: a PR, its post-merge CI or the whole command failed.
	Failed = Marker{"🔴", red}

	// Started: a run starts to merge PRs.
	Started = Marker{"🔄", blue}
	// DryRun: what a run would do without --dry-run.
	DryRun = Marker{"🔵", blue}
	// Summary: the totals of a run.
	Summary = Marker{"📊", blue}
)

// Line returns text as a status line, without a newline at the end. Text over several lines has m
// on the first only. When colored is set, each line that is not empty is in m's color and ends with
// a reset, so that a pager or a search that shows only some of them shows those in color too.
func (m Marker) Line(text string, colored bool) string {
	text = m.symbol + " " + text
	if !colored {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = fmt.Sprintf("\x1b[%dm%s\x1b[0m", m.color, line)
		}
	}
	return strings.Join(lines, "\n")
}
