package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
	"github.com/JakeTRogers/depflow/v3/internal/selection"
	"github.com/JakeTRogers/depflow/v3/internal/status"
	"github.com/JakeTRogers/depflow/v3/internal/terminal"
)

const (
	noOpenDependabotPRsMessage = "No open Dependabot pull requests found."
	noEligiblePRsMessage       = "Nothing to do after applying filters."
	excludedPRsHeading         = "Excluded by filters"
	rerunWithRepoFlagHint      = "rerun with --repo OWNER/REPO"
)

func writeExcludedPRs(writer io.Writer, heading string, excluded []dependabot.ExcludedPR) error {
	if _, err := fmt.Fprintf(writer, "%s (%d):\n", heading, len(excluded)); err != nil {
		return fmt.Errorf("writing excluded PRs heading: %w", err)
	}

	for _, ex := range excluded {
		if _, err := fmt.Fprintf(writer, "#%d %s — %s\n", ex.PR.Number, sanitize(ex.PR.Title), sanitize(ex.Reason)); err != nil {
			return fmt.Errorf("writing excluded PRs item: %w", err)
		}
	}

	return nil
}

// writeExcludedAndDeferred says which PRs the filters excluded from a run and how many --limit
// deferred and, when verbose is set, why the filters did.
func writeExcludedAndDeferred(out printer, selected selection.Result, limit int, verbose bool) error {
	if excluded := selected.Excluded; len(excluded) > 0 {
		numbers := prNumbers(excluded, func(ex dependabot.ExcludedPR) int { return ex.PR.Number })
		if err := out.status(status.LeftOut, "%s: %s", excludedPRsHeading, formatPRNumbers(numbers)); err != nil {
			return err
		}
		if verbose {
			for _, ex := range excluded {
				if err := out.line(detail("#%d %s — %s", ex.PR.Number, oneLine(ex.PR.Title), oneLine(ex.Reason))); err != nil {
					return err
				}
			}
		}
	}
	return writeLimitNotice(out, len(selected.Deferred), limit)
}

// orderLine is the line of a planned PR, the one at index i, in the order of a run.
func orderLine(i int, item planner.PlannedPR) string {
	return sanitize(fmt.Sprintf("%d. #%d [%s] %s", i+1, item.PR.Number, item.Bucket, oneLine(item.PR.Title)))
}

// writeLimitNotice reports how many eligible PRs were deferred because --limit was reached.
func writeLimitNotice(out printer, deferred, limit int) error {
	if deferred == 0 {
		return nil
	}
	return out.status(status.Deferred, "Not included: %d more eligible PR(s) %s", deferred, selection.DeferredReason(limit))
}

func rerunWithRepoHint(suffix string) string {
	suffix = strings.TrimSpace(suffix)
	if suffix == "" {
		return rerunWithRepoFlagHint
	}

	return rerunWithRepoFlagHint + " " + suffix
}

// formatSignals renders the classification fields that scan and plan print on their signal lines.
func formatSignals(classification dependabot.Classification) string {
	return fmt.Sprintf("ecosystem=%s change=%s release=%s grouped=%s type=%s dev-tooling=%s security=%s",
		displayOrUnknown(classification.Ecosystem),
		classification.EffectiveChangeKind(),
		displayOrUnknown(string(classification.ReleaseImpact)),
		yesNo(classification.Grouped),
		displayOrUnknown(string(classification.DependencyType)),
		yesNo(classification.DeveloperTooling),
		securityLabel(classification.Security))
}

func sanitize(value string) string {
	return terminal.Sanitize(value)
}

// detail returns a line that only -v adds: plain text, indented under the status lines.
func detail(format string, args ...any) string {
	return "  " + sanitize(fmt.Sprintf(format, args...))
}

// count returns n things in words, as in "1 PR" or "3 PRs".
func count(n int, thing string) string {
	if n != 1 {
		thing += "s"
	}
	return fmt.Sprintf("%d %s", n, thing)
}

// oneLine joins the lines of value with spaces. A title or a message from gh can hold line breaks,
// which would spread it over several lines of output.
func oneLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
