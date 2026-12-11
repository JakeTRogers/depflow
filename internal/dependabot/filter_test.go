package dependabot

import (
	"reflect"
	"testing"
)

func newFilterPR(number int, title string, draft bool, labels []string, classification Classification) PR {
	return PR{
		Number:         number,
		Title:          title,
		Draft:          draft,
		Labels:         labels,
		Classification: classification,
	}
}

func excludedNumbers(excluded []ExcludedPR) []int {
	numbers := make([]int, 0, len(excluded))
	for _, ex := range excluded {
		numbers = append(numbers, ex.PR.Number)
	}
	return numbers
}

func includedNumbers(included []PR) []int {
	numbers := make([]int, 0, len(included))
	for _, pr := range included {
		numbers = append(numbers, pr.Number)
	}
	return numbers
}

func TestFilterChangeKindAllowList(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "patch", false, nil, Classification{ChangeKind: ChangePatch}),
		newFilterPR(2, "direct major", false, nil, Classification{ChangeKind: ChangeMajor}),
		newFilterPR(3, "grouped major", false, nil, Classification{Grouped: true, ContainsMajorUpdate: true}),
		newFilterPR(4, "minor", false, nil, Classification{ChangeKind: ChangeMinor}),
	}

	included, excluded := Filter(prs, FilterOptions{ChangeKinds: []ChangeKind{ChangePatch, ChangeMinor, ChangeUnknown}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1, 4}) {
		t.Fatalf("included = %#v, want [1 4]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{2, 3}) {
		t.Fatalf("excluded = %#v, want [2 3]", got)
	}

	includedAll, excludedAll := Filter(prs, FilterOptions{})
	if len(excludedAll) != 0 {
		t.Fatalf("excluded with no ChangeKinds restriction = %#v, want none", excludedAll)
	}
	if len(includedAll) != len(prs) {
		t.Fatalf("included with no ChangeKinds restriction = %d, want %d", len(includedAll), len(prs))
	}
}

func TestFilterDraftsExcludedOnlyWhenApplied(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "ready", false, nil, Classification{}),
		newFilterPR(2, "draft", true, nil, Classification{}),
	}

	included, excluded := Filter(prs, FilterOptions{ApplyDraftFilter: true})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("included = %#v, want [1]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("excluded = %#v, want [2]", got)
	}

	includedDraftsOn, _ := Filter(prs, FilterOptions{ApplyDraftFilter: true, IncludeDrafts: true})
	if got := includedNumbers(includedDraftsOn); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("included with IncludeDrafts = %#v, want [1 2]", got)
	}

	includedNoFilter, _ := Filter(prs, FilterOptions{})
	if got := includedNumbers(includedNoFilter); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("included with ApplyDraftFilter=false = %#v, want [1 2]", got)
	}
}

func TestFilterEcosystemAllowAndExclude(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "npm", false, nil, Classification{Ecosystem: "npm-and-yarn"}),
		newFilterPR(2, "go", false, nil, Classification{Ecosystem: "go-modules"}),
		newFilterPR(3, "docker", false, nil, Classification{Ecosystem: "docker"}),
	}

	included, excluded := Filter(prs, FilterOptions{Ecosystems: []string{"npm-and-yarn", "go-modules"}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("included = %#v, want [1 2]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{3}) {
		t.Fatalf("excluded = %#v, want [3]", got)
	}

	included, excluded = Filter(prs, FilterOptions{ExcludeEcosystems: []string{"docker"}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("included = %#v, want [1 2]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{3}) {
		t.Fatalf("excluded = %#v, want [3]", got)
	}
}

func TestFilterDependencyAllowAndExcludeIsSubstringMatch(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "lodash", false, nil, Classification{DependencyName: "lodash"}),
		newFilterPR(2, "react", false, nil, Classification{DependencyName: "react-dom"}),
	}

	included, excluded := Filter(prs, FilterOptions{Dependencies: []string{"react"}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("included = %#v, want [2]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("excluded = %#v, want [1]", got)
	}

	included, excluded = Filter(prs, FilterOptions{ExcludeDependencies: []string{"lodash"}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("included = %#v, want [2]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("excluded = %#v, want [1]", got)
	}
}

func TestFilterRequireLabelRequiresAll(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "both", false, []string{"go", "patch"}, Classification{}),
		newFilterPR(2, "one", false, []string{"go"}, Classification{}),
		newFilterPR(3, "none", false, nil, Classification{}),
	}

	included, excluded := Filter(prs, FilterOptions{RequireLabels: []string{"go", "patch"}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("included = %#v, want [1]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{2, 3}) {
		t.Fatalf("excluded = %#v, want [2 3]", got)
	}
}

func TestFilterRequireLabelTrimsWhitespace(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "both", false, []string{"go", "patch"}, Classification{}),
		newFilterPR(2, "one", false, []string{"go"}, Classification{}),
	}

	included, excluded := Filter(prs, FilterOptions{RequireLabels: []string{"go", " patch"}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("included = %#v, want [1]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("excluded = %#v, want [2]", got)
	}
}

func TestFilterExcludeLabelExcludesAny(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "clean", false, []string{"dependencies"}, Classification{}),
		newFilterPR(2, "blocked", false, []string{"dependencies", "do-not-merge"}, Classification{}),
	}

	included, excluded := Filter(prs, FilterOptions{ExcludeLabels: []string{"do-not-merge", "wip"}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("included = %#v, want [1]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("excluded = %#v, want [2]", got)
	}
}

func TestFilterExcludeLabelTrimsWhitespace(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "clean", false, []string{"dependencies"}, Classification{}),
		newFilterPR(2, "blocked", false, []string{"dependencies", "do-not-merge"}, Classification{}),
	}

	included, excluded := Filter(prs, FilterOptions{ExcludeLabels: []string{" do-not-merge", "wip"}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("included = %#v, want [1]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("excluded = %#v, want [2]", got)
	}
}

func TestFilterSkipGrouped(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "single", false, nil, Classification{Grouped: false}),
		newFilterPR(2, "grouped", false, nil, Classification{Grouped: true}),
	}

	included, excluded := Filter(prs, FilterOptions{SkipGrouped: true})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("included = %#v, want [1]", got)
	}
	if got := excludedNumbers(excluded); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("excluded = %#v, want [2]", got)
	}
}

func TestFilterDependencyTypeAllowList(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "development", false, nil, Classification{DependencyType: DependencyDevelopment}),
		newFilterPR(2, "production", false, nil, Classification{DependencyType: DependencyProduction}),
		newFilterPR(3, "indirect", false, nil, Classification{DependencyType: DependencyIndirect}),
		newFilterPR(4, "unknown", false, nil, Classification{DependencyType: DependencyUnknown}),
		{Number: 5, Classification: normalizeWithCommit(t, "build(deps-dev): bump the ci group across 1 directory with 2 updates", "dependabot/uv/ci-a3a23d4dd4", groupedDevelopmentCommitMessage)},
		{Number: 6, Classification: normalizeWithCommit(t, "build(deps): bump the packages group with 2 updates", "dependabot/uv/packages-a599cde353", groupedMixedCommitMessage)},
	}

	tests := []struct {
		name         string
		types        []DependencyType
		wantIncluded []int
		wantReasons  map[int]string
	}{
		{
			name:         "no restriction when empty",
			wantIncluded: []int{1, 2, 3, 4, 5, 6},
			wantReasons:  map[int]string{},
		},
		{
			name:         "development only, grouped only when every dependency is development",
			types:        []DependencyType{DependencyDevelopment},
			wantIncluded: []int{1, 5},
			wantReasons: map[int]string{
				2: `dependency type "production" not in --dependency-type allow-list`,
				3: `dependency type "indirect" not in --dependency-type allow-list`,
				4: `dependency type "unknown" not in --dependency-type allow-list`,
				6: `dependency type "production" not in --dependency-type allow-list`,
			},
		},
		{
			name:         "several types",
			types:        []DependencyType{DependencyDevelopment, DependencyIndirect},
			wantIncluded: []int{1, 3, 5},
			wantReasons: map[int]string{
				2: `dependency type "production" not in --dependency-type allow-list`,
				4: `dependency type "unknown" not in --dependency-type allow-list`,
				6: `dependency type "production" not in --dependency-type allow-list`,
			},
		},
		{
			name:         "unknown only when listed",
			types:        []DependencyType{DependencyUnknown},
			wantIncluded: []int{4},
			wantReasons: map[int]string{
				1: `dependency type "development" not in --dependency-type allow-list`,
				2: `dependency type "production" not in --dependency-type allow-list`,
				3: `dependency type "indirect" not in --dependency-type allow-list`,
				5: `dependency type "development" not in --dependency-type allow-list`,
				6: `dependency type "production" not in --dependency-type allow-list`,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			included, excluded := Filter(prs, FilterOptions{DependencyTypes: test.types})
			if got := includedNumbers(included); !reflect.DeepEqual(got, test.wantIncluded) {
				t.Fatalf("included = %v, want %v", got, test.wantIncluded)
			}
			reasons := make(map[int]string, len(excluded))
			for _, ex := range excluded {
				reasons[ex.PR.Number] = ex.Reason
			}
			if !reflect.DeepEqual(reasons, test.wantReasons) {
				t.Fatalf("exclusion reasons = %v, want %v", reasons, test.wantReasons)
			}
		})
	}
}

func TestParseChangeKind(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input  string
		want   ChangeKind
		wantOk bool
	}{
		{input: "patch", want: ChangePatch, wantOk: true},
		{input: " Minor ", want: ChangeMinor, wantOk: true},
		{input: "MAJOR", want: ChangeMajor, wantOk: true},
		{input: "unknown", want: ChangeUnknown, wantOk: true},
		{input: "all", wantOk: false},
		{input: "bogus", wantOk: false},
	}

	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			t.Parallel()

			got, ok := ParseChangeKind(test.input)
			if ok != test.wantOk {
				t.Fatalf("ParseChangeKind(%q) ok = %t, want %t", test.input, ok, test.wantOk)
			}
			if ok && got != test.want {
				t.Fatalf("ParseChangeKind(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func TestNormalizeEcosystem(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"go-modules":     "go-modules",
		"go_modules":     "go-modules",
		"GO-MODULES":     "go-modules",
		"gomod":          "go-modules",
		" npm ":          "npm-and-yarn",
		"npm_and_yarn":   "npm-and-yarn",
		"yarn":           "npm-and-yarn",
		"github_actions": "github-actions",
		"actions":        "github-actions",
		"pre_commit":     "pre-commit",
		"mix":            "hex",
		"gitsubmodule":   "submodules",
		"cargo":          "cargo",
		"":               "",
	}
	for input, want := range tests {
		if got := NormalizeEcosystem(input); got != want {
			t.Errorf("NormalizeEcosystem(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestFilterEcosystemAcceptsDependabotConfigNames(t *testing.T) {
	t.Parallel()

	prs := []PR{
		newFilterPR(1, "go", false, nil, Classification{Ecosystem: "go-modules"}),
		newFilterPR(2, "npm", false, nil, Classification{Ecosystem: "npm-and-yarn"}),
		newFilterPR(3, "actions", false, nil, Classification{Ecosystem: "github-actions"}),
	}

	included, _ := Filter(prs, FilterOptions{Ecosystems: []string{"gomod", "github_actions"}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1, 3}) {
		t.Fatalf("allow-list included = %v, want [1 3]", got)
	}

	included, _ = Filter(prs, FilterOptions{ExcludeEcosystems: []string{"npm"}})
	if got := includedNumbers(included); !reflect.DeepEqual(got, []int{1, 3}) {
		t.Fatalf("deny-list included = %v, want [1 3]", got)
	}
}
