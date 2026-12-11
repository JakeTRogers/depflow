package cmd

import (
	"fmt"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
	"github.com/JakeTRogers/depflow/v3/internal/selection"
	"github.com/spf13/cobra"
)

// defaultFilterFlags are the plan and execute flags whose filters apply when the user types
// neither: --change-kind leaves out major updates and --include-drafts leaves out drafts.
type defaultFilterFlags struct {
	changeKinds   []string
	includeDrafts bool
}

func (f *defaultFilterFlags) register(cmd *cobra.Command, includeDraftsUsage string) {
	cmd.Flags().StringSliceVar(&f.changeKinds, "change-kind", defaultChangeKindValues, "include only these change kinds: patch, minor, major, unknown, or all")
	if err := cmd.RegisterFlagCompletionFunc("change-kind", changeKindCompletions); err != nil {
		panic(err)
	}
	cmd.Flags().BoolVar(&f.includeDrafts, "include-drafts", false, includeDraftsUsage)
}

// criteria selects the PRs that cmd's filter flags keep, up to --limit in processing order, and
// records which of the default filters the user typed.
func (f *defaultFilterFlags) criteria(cmd *cobra.Command, opts *commandOptions) (selection.Criteria, error) {
	changeKinds, err := parseChangeKinds(f.changeKinds)
	if err != nil {
		return selection.Criteria{}, err
	}
	filters, err := opts.filterOptions()
	if err != nil {
		return selection.Criteria{}, err
	}
	filters.ChangeKinds = changeKinds
	filters.ExcludeDrafts = !f.includeDrafts
	return selection.Criteria{
		Filters: filters,
		Explicit: selection.Explicit{
			ChangeKinds: cmd.Flags().Changed("change-kind"),
			Drafts:      cmd.Flags().Changed("include-drafts"),
		},
		Limit: opts.limit,
		Order: selection.ProcessingOrder,
	}, nil
}

// scanCriteria selects the PRs that the global filter flags keep, drafts and every change kind
// included, up to --limit in PR-number order.
func scanCriteria(opts *commandOptions) (selection.Criteria, error) {
	filters, err := opts.filterOptions()
	if err != nil {
		return selection.Criteria{}, err
	}
	return selection.Criteria{
		Filters: filters,
		Limit:   opts.limit,
		Order:   selection.NumberOrder,
	}, nil
}

// filterOptions returns the filters of the global filter flags.
func (opts *commandOptions) filterOptions() (dependabot.FilterOptions, error) {
	dependencyTypes, err := parseDependencyTypes(opts.dependencyTypes)
	if err != nil {
		return dependabot.FilterOptions{}, err
	}
	return dependabot.FilterOptions{
		DependencyTypes:     dependencyTypes,
		Ecosystems:          opts.ecosystems,
		ExcludeEcosystems:   opts.excludeEcosystems,
		Dependencies:        opts.dependencies,
		ExcludeDependencies: opts.excludeDependencies,
		RequireLabels:       opts.requireLabels,
		ExcludeLabels:       opts.excludeLabels,
		SkipGrouped:         opts.skipGrouped,
		SecurityOnly:        opts.securityOnly,
	}, nil
}

// parseDependencyTypes parses --dependency-type flag values into an allow-list. No values, as
// an empty --dependency-type= gives, leave dependency types unfiltered.
func parseDependencyTypes(values []string) ([]dependabot.DependencyType, error) {
	dependencyTypes := make([]dependabot.DependencyType, 0, len(values))
	for _, value := range values {
		dependencyType, ok := dependabot.ParseDependencyType(value)
		if !ok {
			return nil, fmt.Errorf("invalid --dependency-type value %q (want production, development, indirect, unknown)", value)
		}
		dependencyTypes = append(dependencyTypes, dependencyType)
	}
	return dependencyTypes, nil
}
