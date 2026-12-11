package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/JakeTRogers/depflow/internal/dependabot"
	"github.com/JakeTRogers/depflow/internal/selection"
	"github.com/spf13/cobra"
)

func newScanCommand(deps commandDeps, opts *commandOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "scan",
		Short: "List open Dependabot pull requests",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			criteria, err := scanCriteria(opts)
			if err != nil {
				return err
			}
			target, err := targetRepository(deps, opts)
			if err != nil {
				return err
			}
			prs, _, err := discover(cmd.Context(), deps, opts, target)
			if err != nil {
				return err
			}
			if err := warnUnmatchedEcosystems(cmd.ErrOrStderr(), prs, opts); err != nil {
				return err
			}

			listed := selection.Select(prs, criteria).Plan.Items
			if len(listed) == 0 {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), noOpenDependabotPRsMessage); err != nil {
					return fmt.Errorf("writing scan output: %w", err)
				}
				return nil
			}

			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Found %d open Dependabot pull request(s)\n\n", len(listed)); err != nil {
				return fmt.Errorf("writing scan header: %w", err)
			}

			for index, item := range listed {
				if index > 0 {
					if _, err := fmt.Fprintln(cmd.OutOrStdout()); err != nil {
						return fmt.Errorf("writing scan separator: %w", err)
					}
				}

				if err := writeScannedPR(cmd.OutOrStdout(), item.PR); err != nil {
					return err
				}
			}

			return nil
		},
	}
}

func writeScannedPR(writer io.Writer, pr dependabot.PR) error {
	classification := pr.Classification
	title := sanitize(pr.Title)
	author := sanitize(pr.Author)
	headRef := sanitize(pr.HeadRef)
	baseRef := sanitize(pr.BaseRef)
	dependencyName := sanitize(classification.DependencyName)
	url := sanitize(pr.URL)

	var builder strings.Builder
	fmt.Fprintf(&builder, "#%d %s\n", pr.Number, title)
	fmt.Fprintf(&builder, "  author: %s  draft: %s\n", author, yesNo(pr.Draft))
	fmt.Fprintf(&builder, "  refs: %s -> %s\n", headRef, baseRef)
	if dependencyName != "" {
		fmt.Fprintf(&builder, "  dependency: %s\n", dependencyName)
	}
	fmt.Fprintf(&builder, "  classification: ecosystem=%s change=%s grouped=%s type=%s dev-tooling=%s security=%s\n",
		displayOrUnknown(classification.Ecosystem),
		classification.EffectiveChangeKind(),
		yesNo(classification.Grouped),
		displayOrUnknown(string(classification.DependencyType)),
		yesNo(classification.DeveloperTooling),
		securityLabel(classification.Security))
	fmt.Fprintf(&builder, "  labels: %s\n", formatLabels(pr.Labels))
	fmt.Fprintf(&builder, "  url: %s\n", url)

	if _, err := io.WriteString(writer, builder.String()); err != nil {
		return fmt.Errorf("writing scan output: %w", err)
	}

	return nil
}
