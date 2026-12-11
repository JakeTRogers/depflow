package cmd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/JakeTRogers/depflow/internal/planner"
	"github.com/JakeTRogers/depflow/internal/repo"
	"github.com/JakeTRogers/depflow/internal/selection"
	"github.com/spf13/cobra"
)

type planOptions struct {
	defaultFilterFlags
	details bool
	output  string
	force   bool
}

func newPlanCommand(deps commandDeps, opts *commandOptions) *cobra.Command {
	planOpts := &planOptions{}

	cmd := &cobra.Command{
		Use:   "plan",
		Short: "Show the deterministic Dependabot processing order",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if planOpts.details && planOpts.output != "" {
				return errors.New("--details cannot be combined with --output; --output writes a plan file instead of the listing")
			}
			if planOpts.force && (planOpts.output == "" || planOpts.output == "-") {
				return errors.New("--force only applies when writing a plan file with --output FILE")
			}
			criteria, err := planOpts.criteria(cmd, opts)
			if err != nil {
				return err
			}
			target, err := targetRepository(deps, opts)
			if err != nil {
				return err
			}

			prs, repository, err := discover(cmd.Context(), deps, opts, target)
			if err != nil {
				return err
			}
			if err := warnUnmatchedEcosystems(cmd.ErrOrStderr(), prs, opts); err != nil {
				return err
			}

			selected := selection.Select(prs, criteria)
			if planOpts.output != "" {
				return writePlanFile(cmd, deps, opts, repository, selected, planOpts)
			}

			plan, excluded := selected.Plan, selected.Excluded
			if len(plan.Items) == 0 && len(excluded) == 0 {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), noOpenDependabotPRsMessage); err != nil {
					return fmt.Errorf("writing plan output: %w", err)
				}
				return nil
			}

			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Planned order for %d Dependabot pull request(s)\n\n", len(plan.Items)); err != nil {
				return fmt.Errorf("writing plan header: %w", err)
			}

			if err := writePlanItems(cmd.OutOrStdout(), plan, planOpts.details); err != nil {
				return err
			}

			if len(excluded) > 0 {
				if len(plan.Items) > 0 {
					if _, err := fmt.Fprintln(cmd.OutOrStdout()); err != nil {
						return fmt.Errorf("writing plan separator: %w", err)
					}
				}
				if err := writeExcludedPRs(cmd.OutOrStdout(), excludedPRsHeading, excluded); err != nil {
					return err
				}
			}

			if len(selected.Deferred) > 0 {
				if _, err := fmt.Fprintln(cmd.OutOrStdout()); err != nil {
					return fmt.Errorf("writing plan output spacing: %w", err)
				}
			}
			return writeLimitNotice(cmd.OutOrStdout(), len(selected.Deferred), opts.limit)
		},
	}

	planOpts.register(cmd, "include draft Dependabot PRs in planning")
	cmd.Flags().BoolVar(&planOpts.details, "details", false, "show full titles, classification signals, reasons, and URLs instead of the compact table")
	cmd.Flags().StringVarP(&planOpts.output, "output", "o", "", "write an editable plan `FILE` for depflow execute --plan (- for stdout)")
	cmd.Flags().BoolVar(&planOpts.force, "force", false, "overwrite an existing --output file")

	return cmd
}

func writePlanItems(writer io.Writer, plan planner.Plan, details bool) error {
	if !details {
		return writeCompactPlan(writer, plan)
	}
	for index, item := range plan.Items {
		if err := writePlannedPR(writer, index+1, item); err != nil {
			return err
		}
		if index+1 < len(plan.Items) {
			if _, err := fmt.Fprintln(writer); err != nil {
				return fmt.Errorf("writing plan separator: %w", err)
			}
		}
	}
	return nil
}

func writeCompactPlan(writer io.Writer, plan planner.Plan) error {
	if len(plan.Items) == 0 {
		return nil
	}
	// The SECURITY column appears only when it has something to show.
	showSecurity := false
	for _, item := range plan.Items {
		showSecurity = showSecurity || item.PR.Classification.Security.Update
	}

	var builder strings.Builder
	builder.WriteString("ORDER\tPR\tBUCKET\tECOSYSTEM\tDEPENDENCY\tCHANGE")
	if showSecurity {
		builder.WriteString("\tSECURITY")
	}
	builder.WriteString("\n")
	for index, item := range plan.Items {
		classification := item.PR.Classification
		dependency := classification.DependencyName
		if strings.TrimSpace(dependency) == "" {
			dependency = item.PR.Title
		}
		fmt.Fprintf(&builder, "%d\t#%d\t%s\t%s\t%s\t%s", index+1, item.PR.Number,
			planCell(string(item.Bucket)), planCell(classification.Ecosystem),
			planCell(dependency), planCell(string(classification.EffectiveChangeKind())))
		if showSecurity {
			security := "-"
			if classification.Security.Update {
				security = securityLabel(classification.Security)
			}
			builder.WriteString("\t" + security)
		}
		builder.WriteString("\n")
	}
	table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', 0)
	if _, err := io.WriteString(table, builder.String()); err != nil {
		return fmt.Errorf("writing compact plan: %w", err)
	}
	if err := table.Flush(); err != nil {
		return fmt.Errorf("writing compact plan: %w", err)
	}
	return nil
}

func planCell(value string) string {
	value = strings.Join(strings.Fields(sanitize(value)), " ")
	if value == "" {
		return "unknown"
	}
	return value
}

func writePlannedPR(writer io.Writer, index int, item planner.PlannedPR) error {
	classification := item.PR.Classification
	title := sanitize(item.PR.Title)
	dependencyName := sanitize(classification.DependencyName)
	reason := sanitize(item.Reason)
	url := sanitize(item.PR.URL)

	var builder strings.Builder
	fmt.Fprintf(&builder, "%d. #%d [%s] %s\n", index, item.PR.Number, item.Bucket, title)
	fmt.Fprintf(&builder, "   signals: ecosystem=%s change=%s grouped=%s type=%s dev-tooling=%s security=%s\n",
		displayOrUnknown(classification.Ecosystem),
		classification.EffectiveChangeKind(),
		yesNo(classification.Grouped),
		displayOrUnknown(string(classification.DependencyType)),
		yesNo(classification.DeveloperTooling),
		securityLabel(classification.Security))
	if dependencyName != "" {
		fmt.Fprintf(&builder, "   dependency: %s\n", dependencyName)
	}
	fmt.Fprintf(&builder, "   reason: %s\n", reason)
	fmt.Fprintf(&builder, "   url: %s\n", url)

	if _, err := io.WriteString(writer, builder.String()); err != nil {
		return fmt.Errorf("writing plan output: %w", err)
	}

	return nil
}

// writePlanFile saves selected as an editable plan for discovered, the repository discovery found
// its PRs in, to planOpts.output ("-" for stdout). Only when discovered is zero does it ask gh for
// the current repository. Status messages go to stderr when the plan itself is written to stdout.
func writePlanFile(cmd *cobra.Command, deps commandDeps, opts *commandOptions, discovered repo.Repository, selected selection.Result, planOpts *planOptions) error {
	toStdout := planOpts.output == "-"
	status := cmd.OutOrStdout()
	if toStdout {
		status = cmd.ErrOrStderr()
	}

	if selected.Empty() {
		if len(selected.Excluded) == 0 {
			return printLine(status, noOpenDependabotPRsMessage)
		}
		return printLine(status, noEligiblePRsMessage)
	}

	repository, err := resolveRepository(cmd.Context(), deps, discovered)
	if err != nil {
		return err
	}

	if toStdout {
		return writeSelection(cmd.OutOrStdout(), repository, selected)
	}

	// O_EXCL refuses an existing file in the same step that creates it, so a hand-edited plan is
	// never replaced unless --force asks for that.
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if planOpts.force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	file, err := os.OpenFile(planOpts.output, flags, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("plan file %s already exists; pass --force to overwrite it", planOpts.output)
	}
	if err != nil {
		return fmt.Errorf("creating plan file: %w", err)
	}
	writeErr := writeSelection(file, repository, selected)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("saving plan file %s: %w", planOpts.output, err)
	}

	summary := fmt.Sprintf("Wrote plan for %d PR(s) to %s", len(selected.Plan.Items), planOpts.output)
	if len(selected.Skipped) > 0 {
		summary += fmt.Sprintf(" (%d more listed as skip)", len(selected.Skipped))
	}
	repoFlag := ""
	if opts.repo != "" {
		repoFlag = " --repo " + opts.repo
	}
	if _, err := fmt.Fprintf(status, "%s.\nEdit it, then run: depflow%s execute --plan %s\n", summary, repoFlag, planOpts.output); err != nil {
		return fmt.Errorf("writing plan output: %w", err)
	}
	return nil
}
