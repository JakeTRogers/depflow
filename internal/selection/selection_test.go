package selection

import (
	"reflect"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
	"github.com/JakeTRogers/depflow/v3/internal/planfile"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
)

// fixturePRs returns open Dependabot PRs whose processing order is #13 [ci], #14 [patch],
// #10 [patch], #11 [minor], #12 [major]. #12 is a major update and #14 a draft, so the default
// filters hold both back.
func fixturePRs() []dependabot.PR {
	return []dependabot.PR{
		{Number: 10, Title: "Bump lodash", Classification: dependabot.Classification{Ecosystem: "npm-and-yarn", DependencyName: "lodash", ChangeKind: dependabot.ChangePatch}},
		{Number: 11, Title: "Bump axios", Classification: dependabot.Classification{Ecosystem: "npm-and-yarn", DependencyName: "axios", ChangeKind: dependabot.ChangeMinor}},
		{Number: 12, Title: "Bump react", Classification: dependabot.Classification{Ecosystem: "npm-and-yarn", DependencyName: "react", ChangeKind: dependabot.ChangeMajor}},
		{Number: 13, Title: "Bump actions/checkout", Classification: dependabot.Classification{Ecosystem: "github-actions", DependencyName: "actions/checkout", ChangeKind: dependabot.ChangePatch, CI: true}},
		{Number: 14, Title: "Bump express", Draft: true, Classification: dependabot.Classification{Ecosystem: "npm-and-yarn", DependencyName: "express", ChangeKind: dependabot.ChangePatch}},
	}
}

// defaultFilters are the filters plan and execute apply when the user types none: no major
// updates and no drafts.
func defaultFilters() dependabot.FilterOptions {
	return dependabot.FilterOptions{
		ChangeKinds:   []dependabot.ChangeKind{dependabot.ChangePatch, dependabot.ChangeMinor, dependabot.ChangeUnknown},
		ExcludeDrafts: true,
	}
}

// line is a PR number with the reason a result gives for it.
type line struct {
	number int
	reason string
}

func TestSelect(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		criteria     Criteria
		wantPlan     []int
		wantExcluded []line
		wantDeferred []int
		wantSkipped  []line
	}{
		{
			name:     "no criteria plans every PR in processing order",
			criteria: Criteria{},
			wantPlan: []int{13, 14, 10, 11, 12},
		},
		{
			name:         "typed filter excludes a PR and leaves it out of the plan file",
			criteria:     Criteria{Filters: dependabot.FilterOptions{ExcludeEcosystems: []string{"github-actions"}}},
			wantPlan:     []int{14, 10, 11, 12},
			wantExcluded: []line{{13, `ecosystem "github-actions" excluded by --exclude-ecosystem`}},
		},
		{
			name:     "default filters exclude PRs and list them as skip lines",
			criteria: Criteria{Filters: defaultFilters()},
			wantPlan: []int{13, 10, 11},
			wantExcluded: []line{
				{12, `change-kind "major" not in --change-kind allow-list`},
				{14, "draft PR (use --include-drafts to include)"},
			},
			wantSkipped: []line{
				{14, "draft PR (use --include-drafts to include)"},
				{12, `change-kind "major" not in --change-kind allow-list`},
			},
		},
		{
			name: "explicit change kinds and drafts leave excluded PRs out of the plan file",
			criteria: Criteria{
				Filters:  defaultFilters(),
				Explicit: Explicit{ChangeKinds: true, Drafts: true},
			},
			wantPlan: []int{13, 10, 11},
			wantExcluded: []line{
				{12, `change-kind "major" not in --change-kind allow-list`},
				{14, "draft PR (use --include-drafts to include)"},
			},
		},
		{
			name: "explicit change kinds still list a default-excluded draft as a skip line",
			criteria: Criteria{
				Filters:  dependabot.FilterOptions{ChangeKinds: []dependabot.ChangeKind{dependabot.ChangePatch}, ExcludeDrafts: true},
				Explicit: Explicit{ChangeKinds: true},
			},
			wantPlan: []int{13, 10},
			wantExcluded: []line{
				{11, `change-kind "minor" not in --change-kind allow-list`},
				{12, `change-kind "major" not in --change-kind allow-list`},
				{14, "draft PR (use --include-drafts to include)"},
			},
			wantSkipped: []line{{14, "draft PR (use --include-drafts to include)"}},
		},
		{
			name: "a typed filter keeps a default-excluded PR out of the plan file",
			criteria: Criteria{Filters: dependabot.FilterOptions{
				ChangeKinds:       defaultFilters().ChangeKinds,
				ExcludeDrafts:     true,
				ExcludeEcosystems: []string{"npm-and-yarn"},
			}},
			wantPlan: []int{13},
			wantExcluded: []line{
				{10, `ecosystem "npm-and-yarn" excluded by --exclude-ecosystem`},
				{11, `ecosystem "npm-and-yarn" excluded by --exclude-ecosystem`},
				{12, `change-kind "major" not in --change-kind allow-list`},
				{14, "draft PR (use --include-drafts to include)"},
			},
		},
		{
			name:     "limit defers the PRs processed last and lists them as skip lines first",
			criteria: Criteria{Filters: defaultFilters(), Limit: 1},
			wantPlan: []int{13},
			wantExcluded: []line{
				{12, `change-kind "major" not in --change-kind allow-list`},
				{14, "draft PR (use --include-drafts to include)"},
			},
			wantDeferred: []int{10, 11},
			wantSkipped: []line{
				{10, "beyond --limit 1"},
				{11, "beyond --limit 1"},
				{14, "draft PR (use --include-drafts to include)"},
				{12, `change-kind "major" not in --change-kind allow-list`},
			},
		},
		{
			name:     "number order lists PRs by number",
			criteria: Criteria{Order: NumberOrder},
			wantPlan: []int{10, 11, 12, 13, 14},
		},
		{
			name:         "number order limit keeps the lowest-numbered PRs",
			criteria:     Criteria{Filters: dependabot.FilterOptions{ExcludeDependencies: []string{"lodash"}}, Order: NumberOrder, Limit: 2},
			wantPlan:     []int{11, 12},
			wantExcluded: []line{{10, `dependency "lodash" excluded by --exclude-dependency`}},
			wantDeferred: []int{13, 14},
			wantSkipped:  []line{{13, "beyond --limit 2"}, {14, "beyond --limit 2"}},
		},
		{
			name:     "limit that every selected PR fits defers nothing",
			criteria: Criteria{Filters: defaultFilters(), Explicit: Explicit{ChangeKinds: true, Drafts: true}, Limit: 3},
			wantPlan: []int{13, 10, 11},
			wantExcluded: []line{
				{12, `change-kind "major" not in --change-kind allow-list`},
				{14, "draft PR (use --include-drafts to include)"},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			result := Select(fixturePRs(), test.criteria)

			if got := planNumbers(result.Plan.Items); !reflect.DeepEqual(got, test.wantPlan) {
				t.Errorf("Plan = %v, want %v", got, test.wantPlan)
			}
			if got := excludedLines(result.Excluded); !reflect.DeepEqual(got, test.wantExcluded) {
				t.Errorf("Excluded = %v, want %v", got, test.wantExcluded)
			}
			if got := planNumbers(result.Deferred); !reflect.DeepEqual(got, test.wantDeferred) {
				t.Errorf("Deferred = %v, want %v", got, test.wantDeferred)
			}
			if got := skippedLines(result.Skipped); !reflect.DeepEqual(got, test.wantSkipped) {
				t.Errorf("Skipped = %v, want %v", got, test.wantSkipped)
			}
		})
	}
}

func planNumbers(items []planner.PlannedPR) []int {
	var numbers []int
	for _, item := range items {
		numbers = append(numbers, item.PR.Number)
	}
	return numbers
}

func excludedLines(excluded []dependabot.ExcludedPR) []line {
	var lines []line
	for _, ex := range excluded {
		lines = append(lines, line{number: ex.PR.Number, reason: ex.Reason})
	}
	return lines
}

func skippedLines(skipped []planfile.Skipped) []line {
	var lines []line
	for _, skip := range skipped {
		lines = append(lines, line{number: skip.Item.PR.Number, reason: skip.Reason})
	}
	return lines
}

func TestResultEmpty(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		prs      []dependabot.PR
		criteria Criteria
		want     bool
	}{
		{name: "no PRs", want: true},
		{name: "selected PRs", prs: fixturePRs(), want: false},
		{
			name:     "only skip lines, from a filter left at its default",
			prs:      fixturePRs(),
			criteria: Criteria{Filters: dependabot.FilterOptions{ChangeKinds: []dependabot.ChangeKind{dependabot.ChangeUnknown}}},
			want:     false,
		},
		{
			name:     "only PRs a typed filter excluded",
			prs:      fixturePRs(),
			criteria: Criteria{Filters: dependabot.FilterOptions{ExcludeEcosystems: []string{"npm-and-yarn", "github-actions"}}},
			want:     true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if got := Select(test.prs, test.criteria).Empty(); got != test.want {
				t.Fatalf("Empty() = %v, want %v", got, test.want)
			}
		})
	}
}
