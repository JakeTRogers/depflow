package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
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

// writeLimitNotice reports how many eligible PRs were deferred because --limit was reached.
func writeLimitNotice(deps commandDeps, writer io.Writer, deferred, limit int) error {
	if deferred == 0 {
		return nil
	}
	return deps.printStatus(writer, status.Deferred, "Not included: %d more eligible PR(s) %s", deferred, selection.DeferredReason(limit))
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

func sanitizeError(err error) string {
	if err == nil {
		return ""
	}

	return sanitize(err.Error())
}

// detail returns a line that only -v adds: plain text, indented under the status lines.
func detail(format string, args ...any) string {
	return "  " + sanitize(fmt.Sprintf(format, args...))
}

// oneLine joins the lines of value with spaces. A title or a message from gh can hold line breaks,
// which would spread it over several lines of output.
func oneLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
