package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/JakeTRogers/depflow/internal/dependabot"
	"github.com/JakeTRogers/depflow/internal/discovery"
	"github.com/JakeTRogers/depflow/internal/githubcli"
	"github.com/JakeTRogers/depflow/internal/planner"
	"github.com/JakeTRogers/depflow/internal/repo"
	"github.com/spf13/cobra"
)

// discover finds the open Dependabot PRs of target, or of the repository gh infers when target
// is zero, and applies the commands' policies to the outcome: a failed list suggests --repo when
// the user did not give it, and --security-only fails when the alerts it selects by cannot be
// read.
func discover(ctx context.Context, deps commandDeps, opts *commandOptions, target repo.Repository) ([]dependabot.PR, error) {
	if opts.limit < 1 {
		return nil, fmt.Errorf("limit must be greater than zero")
	}

	result, err := discovery.Discover(ctx, deps.lister, discovery.Query{Repository: target, Limit: opts.limit})
	if err != nil {
		// --repo cannot help a cancelled run, nor one where gh is not logged in.
		if strings.TrimSpace(opts.repo) == "" && ctx.Err() == nil && !errors.Is(err, githubcli.ErrAuthRequired) {
			return nil, fmt.Errorf("%w; %s", err, rerunWithRepoHint("if the current repository cannot be inferred"))
		}
		return nil, err
	}

	if opts.securityOnly && result.AlertsErr != nil {
		if errors.Is(result.AlertsErr, discovery.ErrUnknownRepository) {
			return nil, errors.New("--security-only needs the repository's Dependabot alerts, but its host could not be determined; pass --repo")
		}
		return nil, fmt.Errorf("--security-only needs read access to the repository's Dependabot alerts: %w", result.AlertsErr)
	}
	return result.PRs, nil
}

// securityLabel describes a PR's security status: its alert severity, "no", or "unknown" when
// alerts could not be read.
func securityLabel(status dependabot.SecurityStatus) string {
	switch {
	case !status.Checked:
		return "unknown"
	case !status.Update:
		return "no"
	case status.Severity == "":
		return "yes"
	default:
		return sanitize(status.Severity)
	}
}

// applyLimit caps prs to opts.limit. Callers apply this after classification filtering so
// --limit bounds the eligible result set rather than the raw discovered set.
func applyLimit(prs []dependabot.PR, opts *commandOptions) []dependabot.PR {
	if len(prs) > opts.limit {
		return prs[:opts.limit]
	}
	return prs
}

// warnUnmatchedEcosystems flags --ecosystem and --exclude-ecosystem values that match none of the
// discovered PRs, which usually means a typo; for an exclusion that means nothing was excluded.
func warnUnmatchedEcosystems(writer io.Writer, prs []dependabot.PR, opts *commandOptions) error {
	if len(prs) == 0 {
		return nil
	}

	found := make(map[string]struct{}, len(prs))
	for _, pr := range prs {
		found[dependabot.NormalizeEcosystem(pr.Classification.Ecosystem)] = struct{}{}
	}
	names := make([]string, 0, len(found))
	for name := range found {
		names = append(names, displayOrUnknown(name))
	}
	sort.Strings(names)

	for _, flag := range []struct {
		name   string
		values []string
	}{
		{name: "ecosystem", values: opts.ecosystems},
		{name: "exclude-ecosystem", values: opts.excludeEcosystems},
	} {
		for _, value := range flag.values {
			if _, ok := found[dependabot.NormalizeEcosystem(value)]; ok {
				continue
			}
			if _, err := fmt.Fprintf(writer, "Warning: --%s %q matches no open Dependabot PRs (ecosystems found: %s)\n", flag.name, sanitize(value), sanitize(strings.Join(names, ", "))); err != nil {
				return fmt.Errorf("writing ecosystem warning: %w", err)
			}
		}
	}
	return nil
}

// limitPlan keeps the first opts.limit items of an ordered plan, so --limit selects the PRs that
// would be processed first, and returns the items it cut.
func limitPlan(plan planner.Plan, opts *commandOptions) (planner.Plan, []planner.PlannedPR) {
	if len(plan.Items) <= opts.limit {
		return plan, nil
	}
	return planner.Plan{Items: plan.Items[:opts.limit:opts.limit]}, plan.Items[opts.limit:]
}

// limitReason explains why a PR cut by --limit was left out.
func limitReason(opts *commandOptions) string {
	return fmt.Sprintf("beyond --limit %d", opts.limit)
}

func writeLimitNotice(writer io.Writer, cut int, opts *commandOptions) error {
	if cut == 0 {
		return nil
	}
	if _, err := fmt.Fprintf(writer, "Not included: %d more eligible PR(s) %s\n", cut, limitReason(opts)); err != nil {
		return fmt.Errorf("writing limit notice: %w", err)
	}
	return nil
}

// defaultChangeKindValues mirrors the historical default of excluding major version updates
// unless explicitly requested.
var defaultChangeKindValues = []string{"patch", "minor", "unknown"}

const changeKindAll = "all"

// changeKindCompletions provides shell completion for the --change-kind flag values.
var changeKindCompletions = cobra.FixedCompletions(
	[]string{
		cobra.CompletionWithDesc("patch", "patch version updates (e.g. 1.2.3 -> 1.2.4)"),
		cobra.CompletionWithDesc("minor", "minor version updates (e.g. 1.2.3 -> 1.3.0)"),
		cobra.CompletionWithDesc("major", "major version updates (e.g. 1.2.3 -> 2.0.0)"),
		cobra.CompletionWithDesc("unknown", "updates whose version bump could not be classified"),
		cobra.CompletionWithDesc(changeKindAll, "disable change-kind filtering entirely"),
	},
	cobra.ShellCompDirectiveNoFileComp,
)

// parseChangeKinds parses --change-kind flag values into an allow-list. The special value
// "all" (anywhere in the list) disables change-kind filtering entirely (returns nil, nil).
func parseChangeKinds(values []string) ([]dependabot.ChangeKind, error) {
	kinds := make([]dependabot.ChangeKind, 0, len(values))
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), changeKindAll) {
			return nil, nil
		}
		kind, ok := dependabot.ParseChangeKind(value)
		if !ok {
			return nil, fmt.Errorf("invalid --change-kind value %q (want patch, minor, major, unknown, or all)", value)
		}
		kinds = append(kinds, kind)
	}
	return kinds, nil
}

// dependencyTypesFlag is the --dependency-type allow-list. Like a string slice flag it is
// repeatable and comma-separated, but it rejects any value that is not a dependency type while
// the flags are parsed, before a command runs.
type dependencyTypesFlag struct {
	types *[]dependabot.DependencyType
}

func (f dependencyTypesFlag) Set(value string) error {
	for part := range strings.SplitSeq(value, ",") {
		dependencyType, ok := dependabot.ParseDependencyType(part)
		if !ok {
			return fmt.Errorf("%q must be production, development, indirect, or unknown", strings.TrimSpace(part))
		}
		*f.types = append(*f.types, dependencyType)
	}
	return nil
}

func (f dependencyTypesFlag) String() string {
	values := make([]string, 0, len(*f.types))
	for _, dependencyType := range *f.types {
		values = append(values, string(dependencyType))
	}
	return strings.Join(values, ",")
}

func (dependencyTypesFlag) Type() string {
	return "strings"
}

// dependencyTypeCompletions provides shell completion for the --dependency-type flag values.
var dependencyTypeCompletions = cobra.FixedCompletions(
	[]string{
		cobra.CompletionWithDesc(string(dependabot.DependencyProduction), "direct dependencies declared for production use"),
		cobra.CompletionWithDesc(string(dependabot.DependencyDevelopment), "direct dependencies declared for development only"),
		cobra.CompletionWithDesc(string(dependabot.DependencyIndirect), "transitive dependencies"),
		cobra.CompletionWithDesc(string(dependabot.DependencyUnknown), "updates whose commit metadata gives no dependency type"),
	},
	cobra.ShellCompDirectiveNoFileComp,
)

func buildFilterOptions(opts *commandOptions, changeKinds []dependabot.ChangeKind, includeDrafts, applyDraftFilter bool) dependabot.FilterOptions {
	return dependabot.FilterOptions{
		ChangeKinds:         changeKinds,
		DependencyTypes:     opts.dependencyTypes,
		Ecosystems:          opts.ecosystems,
		ExcludeEcosystems:   opts.excludeEcosystems,
		Dependencies:        opts.dependencies,
		ExcludeDependencies: opts.excludeDependencies,
		RequireLabels:       opts.requireLabels,
		ExcludeLabels:       opts.excludeLabels,
		SkipGrouped:         opts.skipGrouped,
		SecurityOnly:        opts.securityOnly,
		IncludeDrafts:       includeDrafts,
		ApplyDraftFilter:    applyDraftFilter,
	}
}

func displayOrUnknown(value string) string {
	value = sanitize(value)
	if strings.TrimSpace(value) == "" {
		return "unknown"
	}

	return value
}

func formatLabels(labels []string) string {
	if len(labels) == 0 {
		return "(none)"
	}

	formatted := make([]string, 0, len(labels))
	for _, label := range labels {
		label = sanitize(label)
		if strings.TrimSpace(label) == "" {
			continue
		}
		formatted = append(formatted, label)
	}

	if len(formatted) == 0 {
		return "(none)"
	}

	return strings.Join(formatted, ", ")
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}

	return "no"
}
