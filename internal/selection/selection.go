// Package selection chooses which open Dependabot PRs a command acts on: it filters them, plans
// them and applies the limit, and says what became of every PR it left out.
package selection

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
	"github.com/JakeTRogers/depflow/v3/internal/planfile"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
)

// Criteria is what to select from the open Dependabot PRs.
type Criteria struct {
	// Filters are the filters in force, including any change-kind and draft filters that apply
	// by default.
	Filters dependabot.FilterOptions
	// Explicit records which of the filters with a default the user set explicitly.
	Explicit Explicit
	// Limit is the most PRs to select; the rest are deferred. Zero selects every PR.
	Limit int
	// Order is the order PRs are listed in, and so which PRs Limit keeps.
	Order Order
}

// Order is an order Select lists PRs in.
type Order int

const (
	// ProcessingOrder lists PRs in the order a run processes them, so Limit keeps the PRs
	// processed first.
	ProcessingOrder Order = iota
	// NumberOrder lists PRs by PR number, so Limit keeps the lowest-numbered PRs.
	NumberOrder
)

// Explicit records which of the filters with a default the user set explicitly. Every other
// filter in Criteria.Filters is one the user typed. A PR that only filters left at their default
// exclude is listed as a skip line, so an edit can include it; a PR that a filter the user typed
// excludes is left out of the plan file.
type Explicit struct {
	// ChangeKinds reports that the user set Filters.ChangeKinds.
	ChangeKinds bool
	// Drafts reports that the user chose whether to exclude drafts.
	Drafts bool
}

// Result is what Select chose, and what became of the PRs it left out.
type Result struct {
	// Plan is the selected PRs in Criteria.Order.
	Plan planner.Plan
	// Excluded are the PRs a filter removed, in the order Select was given them, each with the
	// reason of the first filter that removed it.
	Excluded []dependabot.ExcludedPR
	// Deferred are the PRs beyond Criteria.Limit, in Criteria.Order, left for a later run.
	Deferred []planner.PlannedPR
	// Skipped are the skip lines a plan file lists: the Deferred PRs, then the Excluded PRs that
	// only filters left at their default removed.
	Skipped []planfile.Skipped
}

// Empty reports whether r has nothing for a plan file to list: no selected PRs and no skip lines.
func (r Result) Empty() bool {
	return len(r.Plan.Items) == 0 && len(r.Skipped) == 0
}

// Select filters prs by criteria, plans the rest and applies the limit.
func Select(prs []dependabot.PR, criteria Criteria) Result {
	included, excluded := dependabot.Filter(prs, criteria.Filters)
	selected := arrange(included, criteria.Order)
	var deferred []planner.PlannedPR
	if criteria.Limit > 0 && len(selected) > criteria.Limit {
		selected, deferred = selected[:criteria.Limit:criteria.Limit], selected[criteria.Limit:]
	}

	skipped := make([]planfile.Skipped, 0, len(deferred))
	for _, item := range deferred {
		skipped = append(skipped, planfile.Skipped{Item: item, Reason: DeferredReason(criteria.Limit)})
	}
	skipped = append(skipped, heldBackByDefault(prs, excluded, criteria)...)

	return Result{
		Plan:     planner.Plan{Items: selected},
		Excluded: excluded,
		Deferred: deferred,
		Skipped:  skipped,
	}
}

// DeferredReason is why a PR beyond limit was deferred, as its skip line gives it.
func DeferredReason(limit int) string {
	return fmt.Sprintf("beyond --limit %d", limit)
}

// heldBackByDefault returns the excluded PRs that only default filters removed, as skip lines in
// criteria's order. Each keeps the reason it was excluded for.
func heldBackByDefault(prs []dependabot.PR, excluded []dependabot.ExcludedPR, criteria Criteria) []planfile.Skipped {
	typed := criteria.Filters
	if !criteria.Explicit.ChangeKinds {
		typed.ChangeKinds = nil
	}
	if !criteria.Explicit.Drafts {
		typed.ExcludeDrafts = false
	}
	candidates, _ := dependabot.Filter(prs, typed)

	reasons := make(map[int]string, len(excluded))
	for _, ex := range excluded {
		reasons[ex.PR.Number] = ex.Reason
	}
	var held []dependabot.PR
	for _, pr := range candidates {
		if _, ok := reasons[pr.Number]; ok {
			held = append(held, pr)
		}
	}

	var skipped []planfile.Skipped
	for _, item := range arrange(held, criteria.Order) {
		skipped = append(skipped, planfile.Skipped{Item: item, Reason: reasons[item.PR.Number]})
	}
	return skipped
}

// arrange plans prs and lists them in order.
func arrange(prs []dependabot.PR, order Order) []planner.PlannedPR {
	items := planner.Build(prs).Items
	if order == NumberOrder {
		slices.SortFunc(items, func(a, b planner.PlannedPR) int { return cmp.Compare(a.PR.Number, b.PR.Number) })
	}
	return items
}
