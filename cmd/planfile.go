package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/planfile"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
	"github.com/JakeTRogers/depflow/v3/internal/selection"
	"github.com/spf13/cobra"
)

const (
	noPickLinesMessage     = "Nothing to do: plan has no pick lines."
	noOpenPickedPRsMessage = "Nothing to do: none of the picked PRs can be processed."
)

// planFileConflictingFlags shape which PRs a generated plan contains, so they have no meaning
// when executing a saved plan.
var planFileConflictingFlags = []string{
	"limit",
	"ecosystem",
	"exclude-ecosystem",
	"dependency",
	"exclude-dependency",
	"require-label",
	"exclude-label",
	"dependency-type",
	"skip-grouped",
	"security-only",
	"change-kind",
	"include-drafts",
}

func rejectFilterFlagsWithPlanFile(cmd *cobra.Command) error {
	for _, name := range planFileConflictingFlags {
		if cmd.Flags().Changed(name) {
			return fmt.Errorf("flag --%s cannot be used with --plan; pass filters to `depflow plan -o FILE` when generating the plan", name)
		}
	}
	return nil
}

func writePlanFileNotices(w io.Writer, res planfile.Resolution, reportUnlisted bool) error {
	var builder strings.Builder
	if len(res.NotProcessed) > 0 {
		fmt.Fprintf(&builder, "Not processed (not an open Dependabot PR): %s\n", formatPRNumbers(res.NotProcessed))
	}
	for _, drift := range res.Blocked {
		fmt.Fprintf(&builder, "Not processed: #%d is now [major], was [%s] when planned; change its bucket to [major] in the plan file to include it\n", drift.Number, sanitize(string(drift.Was)))
	}
	for _, drift := range res.Drifted {
		fmt.Fprintf(&builder, "Warning: #%d is now [%s], was [%s] when planned\n", drift.Number, drift.Now, sanitize(string(drift.Was)))
	}
	if reportUnlisted && res.Unlisted > 0 {
		fmt.Fprintf(&builder, "Left alone: %d open Dependabot PR(s) not listed in the plan file\n", res.Unlisted)
	}
	if builder.Len() == 0 {
		return nil
	}
	builder.WriteString("\n")

	if _, err := io.WriteString(w, builder.String()); err != nil {
		return fmt.Errorf("writing plan file notices: %w", err)
	}
	return nil
}

func formatPRNumbers(numbers []int) string {
	formatted := make([]string, 0, len(numbers))
	for _, number := range numbers {
		formatted = append(formatted, fmt.Sprintf("#%d", number))
	}
	return strings.Join(formatted, ", ")
}

// planFromFile reads a saved plan from path ("-" for stdin) and resolves it against the
// currently open Dependabot PRs of target, or of the repository gh infers when target is zero.
func planFromFile(cmd *cobra.Command, deps commandDeps, opts *commandOptions, target repo.Repository, path string) (planfile.Resolution, repo.Repository, error) {
	file, err := readPlanFile(cmd, path)
	if err != nil {
		return planfile.Resolution{}, repo.Repository{}, err
	}

	repository, err := resolveRepository(cmd.Context(), deps, target)
	if err != nil {
		return planfile.Resolution{}, repo.Repository{}, err
	}

	prs, _, err := discover(cmd.Context(), deps, opts, repository)
	if err != nil {
		return planfile.Resolution{}, repo.Repository{}, err
	}

	res, err := planfile.Resolve(file, repository, prs)
	return res, repository, err
}

func readPlanFile(cmd *cobra.Command, path string) (planfile.File, error) {
	if path == "-" {
		file, err := planfile.Parse(cmd.InOrStdin())
		if err != nil {
			return planfile.File{}, fmt.Errorf("reading plan from stdin: %w", err)
		}
		return file, nil
	}

	file, err := parsePlanFilePath(path)
	if err != nil {
		return planfile.File{}, fmt.Errorf("reading plan file %s: %w", path, err)
	}
	return file, nil
}

func parsePlanFilePath(path string) (file planfile.File, err error) {
	reader, err := os.Open(path)
	if err != nil {
		return planfile.File{}, err
	}
	defer func() {
		err = errors.Join(err, reader.Close())
	}()

	return planfile.Parse(reader)
}

// planFromEditor renders the PRs that criteria selects from target, or from the repository gh
// infers when target is zero, to a temporary plan file, lets the user edit it, and resolves the
// result against the repository discovery found the PRs in. ok is false when there was nothing to
// edit and a message was printed.
func planFromEditor(cmd *cobra.Command, deps commandDeps, opts *commandOptions, target repo.Repository, criteria selection.Criteria) (res planfile.Resolution, repository repo.Repository, ok bool, err error) {
	prs, discovered, err := discover(cmd.Context(), deps, opts, target)
	if err != nil {
		return planfile.Resolution{}, repo.Repository{}, false, err
	}
	if err := warnUnmatchedEcosystems(cmd.ErrOrStderr(), prs, opts); err != nil {
		return planfile.Resolution{}, repo.Repository{}, false, err
	}
	if len(prs) == 0 {
		return planfile.Resolution{}, repo.Repository{}, false, printLine(cmd.OutOrStdout(), noOpenDependabotPRsMessage)
	}

	selected := selection.Select(prs, criteria)
	if selected.Empty() {
		return planfile.Resolution{}, repo.Repository{}, false, printLine(cmd.OutOrStdout(), noEligiblePRsMessage)
	}

	if deps.editor == nil {
		return planfile.Resolution{}, repo.Repository{}, false, errors.New("editing plan: no editor configured")
	}

	repository, err = resolveRepository(cmd.Context(), deps, discovered)
	if err != nil {
		return planfile.Resolution{}, repo.Repository{}, false, err
	}

	path, err := writeTempPlanFile(repository, selected)
	if err != nil {
		return planfile.Resolution{}, repo.Repository{}, false, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
		}
	}()

	if err := deps.editor.Edit(cmd.Context(), path); err != nil {
		return planfile.Resolution{}, repo.Repository{}, false, fmt.Errorf("editing plan: %w", err)
	}

	file, err := parsePlanFilePath(path)
	if err == nil {
		res, err = planfile.Resolve(file, repository, prs)
	}
	if err != nil {
		keep = true
		return planfile.Resolution{}, repo.Repository{}, false, fmt.Errorf("edited plan: %w (kept at %s; fix it and rerun with --plan %s)", err, path, path)
	}

	return res, repository, true, nil
}

// writeSelection writes selected to w as a plan file for repository: a pick line for each selected
// PR, in order, then its skip lines.
func writeSelection(w io.Writer, repository repo.Repository, selected selection.Result) error {
	return planfile.Write(w, repository.String(), time.Now(), selected.Plan.Items, selected.Skipped)
}

func writeTempPlanFile(repository repo.Repository, selected selection.Result) (string, error) {
	file, err := os.CreateTemp("", "depflow-plan-*.txt")
	if err != nil {
		return "", fmt.Errorf("creating plan file: %w", err)
	}

	writeErr := writeSelection(file, repository, selected)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(file.Name())
		return "", fmt.Errorf("saving plan file: %w", err)
	}

	return file.Name(), nil
}

func printLine(w io.Writer, line string) error {
	if _, err := fmt.Fprintln(w, line); err != nil {
		return fmt.Errorf("writing output: %w", err)
	}
	return nil
}
