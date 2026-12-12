package planner

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
)

func TestBuildOrdersByBucket(t *testing.T) {
	t.Parallel()

	plan := Build([]dependabot.PR{
		newPR(7, "major", dependabot.Classification{ChangeKind: dependabot.ChangeMajor, PreviousVersion: "1.0.0", NextVersion: "2.0.0"}),
		newPR(4, "minor", dependabot.Classification{ChangeKind: dependabot.ChangeMinor}),
		newPR(2, "dev", dependabot.Classification{ChangeKind: dependabot.ChangeMinor, DeveloperTooling: true, DevToolingKeywords: []string{"golangci-lint"}}),
		newPR(6, "unknown", dependabot.Classification{ChangeKind: dependabot.ChangeUnknown}),
		newPR(5, "grouped", dependabot.Classification{ChangeKind: dependabot.ChangePatch, Grouped: true}),
		newPR(3, "patch", dependabot.Classification{ChangeKind: dependabot.ChangePatch}),
		newPR(1, "ci", dependabot.Classification{ChangeKind: dependabot.ChangePatch, Ecosystem: "github-actions", CI: true}),
	})

	got := planNumbers(plan)
	want := []int{1, 2, 3, 4, 5, 6, 7}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %#v, want %#v", got, want)
	}
	if plan.Items[4].Bucket != BucketGrouped {
		t.Fatalf("grouped bucket = %q, want %q", plan.Items[4].Bucket, BucketGrouped)
	}
	if plan.Items[4].Reason != "grouped update sorts after simple low-risk updates" {
		t.Fatalf("grouped reason = %q", plan.Items[4].Reason)
	}
}

func TestBuildUsesDeterministicTieBreakers(t *testing.T) {
	t.Parallel()

	left := []dependabot.PR{
		newPR(9, "Bump zebra from 1.0.0 to 1.0.1", dependabot.Classification{Ecosystem: "go-modules", DependencyName: "zebra", ChangeKind: dependabot.ChangePatch}),
		newPR(4, "Bump alpha from 1.0.0 to 1.0.1", dependabot.Classification{Ecosystem: "npm-and-yarn", DependencyName: "alpha", ChangeKind: dependabot.ChangePatch}),
		newPR(3, "Bump alpha from 1.0.0 to 1.0.1", dependabot.Classification{Ecosystem: "go-modules", DependencyName: "alpha", ChangeKind: dependabot.ChangePatch}),
	}
	right := []dependabot.PR{left[2], left[1], left[0]}

	leftPlan := Build(left)
	rightPlan := Build(right)

	leftNumbers := planNumbers(leftPlan)
	rightNumbers := planNumbers(rightPlan)
	if !reflect.DeepEqual(leftNumbers, rightNumbers) {
		t.Fatalf("left order = %#v, right order = %#v", leftNumbers, rightNumbers)
	}

	want := []int{3, 9, 4}
	if !reflect.DeepEqual(leftNumbers, want) {
		t.Fatalf("order = %#v, want %#v", leftNumbers, want)
	}
}

func TestRankHelpers(t *testing.T) {
	t.Parallel()

	if got := bucketRank(BucketUnknown); got != 6 {
		t.Fatalf("bucketRank(BucketUnknown) = %d, want 6", got)
	}
	if got := bucketRank(BucketMajor); got != 7 {
		t.Fatalf("bucketRank(BucketMajor) = %d, want 7", got)
	}
	if got := bucketRank(Bucket("infra-sensitive")); got != 8 {
		t.Fatalf("bucketRank(infra-sensitive) = %d, want 8", got)
	}
	if got := changeKindRank(dependabot.ChangeMajor); got != 4 {
		t.Fatalf("changeKindRank(ChangeMajor) = %d, want 4", got)
	}
	if got := changeKindRank(dependabot.ChangeKind("other")); got != 5 {
		t.Fatalf("changeKindRank(other) = %d, want 5", got)
	}
}

func TestBuildReasonBranches(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		classification dependabot.Classification
		bucket         Bucket
		wantContains   string
	}{
		{name: "major", classification: dependabot.Classification{PreviousVersion: "1.0.0", NextVersion: "2.0.0"}, bucket: BucketMajor, wantContains: "major update from 1.0.0 to 2.0.0"},
		{name: "grouped major fallback", classification: dependabot.Classification{Grouped: true, ContainsMajorUpdate: true}, bucket: BucketMajor, wantContains: "contains at least one major version bump"},
		{name: "unknown", classification: dependabot.Classification{}, bucket: BucketUnknown, wantContains: "conservative unknown bucket"},
		{name: "commit update", classification: dependabot.Classification{PreviousVersion: "08eba0b27e820071cde6df949e0beb9ba4906955", NextVersion: "34e1148"}, bucket: BucketUnknown, wantContains: "commit update from 08eba0b to 34e1148"},
		{name: "mixed commit update keeps version", classification: dependabot.Classification{PreviousVersion: "v1.2.3-beta.1", NextVersion: "34e1148"}, bucket: BucketUnknown, wantContains: "from v1.2.3-beta.1 to 34e1148"},
		{name: "dev", classification: dependabot.Classification{DevToolingKeywords: []string{"golangci-lint"}}, bucket: BucketDevTooling, wantContains: "golangci-lint"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			reason := buildReason(test.classification, test.bucket)
			if !strings.Contains(reason, test.wantContains) {
				t.Fatalf("reason = %q, want substring %q", reason, test.wantContains)
			}
		})
	}
}

func TestSelectBucketTreatsAnyMajorSignalAsMajor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		classification dependabot.Classification
		want           Bucket
	}{
		{
			name: "grouped body major",
			classification: dependabot.Classification{
				Grouped:             true,
				ContainsMajorUpdate: true,
			},
			want: BucketMajor,
		},
		{
			name: "developer tooling body major",
			classification: dependabot.Classification{
				DeveloperTooling:    true,
				ContainsMajorUpdate: true,
			},
			want: BucketMajor,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if got := selectBucket(test.classification); got != test.want {
				t.Fatalf("selectBucket() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestBuildOrderedFollowsGivenOrder(t *testing.T) {
	t.Parallel()

	prs := []dependabot.PR{
		newPR(1, "ci", dependabot.Classification{ChangeKind: dependabot.ChangePatch, Ecosystem: "github-actions", CI: true}),
		newPR(2, "patch", dependabot.Classification{ChangeKind: dependabot.ChangePatch}),
		newPR(3, "major", dependabot.Classification{ChangeKind: dependabot.ChangeMajor}),
		newPR(4, "minor", dependabot.Classification{ChangeKind: dependabot.ChangeMinor}),
	}

	tests := []struct {
		name  string
		order []int
		want  []int
	}{
		{name: "explicit order", order: []int{3, 1, 4, 2}, want: []int{3, 1, 4, 2}},
		{name: "unlisted PRs keep planner order after listed ones", order: []int{4}, want: []int{4, 1, 2, 3}},
		{name: "unknown numbers ignored", order: []int{99, 2, 1}, want: []int{2, 1, 4, 3}},
		{name: "empty order matches Build", order: nil, want: []int{1, 2, 4, 3}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			plan := BuildOrdered(prs, test.order)
			if got := planNumbers(plan); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("order = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestBuildOrderedKeepsBucketAndReason(t *testing.T) {
	t.Parallel()

	plan := BuildOrdered([]dependabot.PR{
		newPR(1, "patch", dependabot.Classification{ChangeKind: dependabot.ChangePatch}),
		newPR(2, "major", dependabot.Classification{ChangeKind: dependabot.ChangeMajor}),
	}, []int{2, 1})

	if plan.Items[0].Bucket != BucketMajor {
		t.Fatalf("first bucket = %q, want %q", plan.Items[0].Bucket, BucketMajor)
	}
	if plan.Items[0].Reason != "major update sorts last" {
		t.Fatalf("first reason = %q", plan.Items[0].Reason)
	}
}

func newPR(number int, title string, classification dependabot.Classification) dependabot.PR {
	return dependabot.PR{
		Number:         number,
		Title:          title,
		Classification: classification,
	}
}

func planNumbers(plan Plan) []int {
	numbers := make([]int, 0, len(plan.Items))
	for _, item := range plan.Items {
		numbers = append(numbers, item.PR.Number)
	}

	return numbers
}

func TestBuildOrdersSecurityUpdatesFirstWithinBucket(t *testing.T) {
	t.Parallel()

	patch := func(number int, dependency string, security dependabot.SecurityStatus) dependabot.PR {
		return dependabot.PR{Number: number, Title: "Bump " + dependency, Classification: dependabot.Classification{
			Ecosystem: "npm-and-yarn", DependencyName: dependency, PreviousVersion: "1.0.0", NextVersion: "1.0.1",
			ChangeKind: dependabot.ChangePatch, Security: security,
		}}
	}
	minor := dependabot.PR{Number: 9, Title: "Bump zz", Classification: dependabot.Classification{
		DependencyName: "zz", PreviousVersion: "1.0.0", NextVersion: "1.1.0", ChangeKind: dependabot.ChangeMinor,
		Security: dependabot.SecurityStatus{Checked: true, Update: true, Severity: "critical"},
	}}

	plan := Build([]dependabot.PR{
		patch(1, "aaa", dependabot.SecurityStatus{Checked: true}),
		patch(2, "bbb", dependabot.SecurityStatus{Checked: true, Update: true, Severity: "low"}),
		patch(3, "ccc", dependabot.SecurityStatus{Checked: true, Update: true, Severity: "high"}),
		minor,
	})

	var order []int
	for _, item := range plan.Items {
		order = append(order, item.PR.Number)
	}
	// Security sorts within a bucket only: the critical minor update stays after every patch.
	if !reflect.DeepEqual(order, []int{3, 2, 1, 9}) {
		t.Fatalf("order = %v, want [3 2 1 9]", order)
	}
	if !strings.HasSuffix(plan.Items[0].Reason, "; fixes a high-severity Dependabot alert") {
		t.Fatalf("reason = %q, want security suffix", plan.Items[0].Reason)
	}
	if strings.Contains(plan.Items[2].Reason, "Dependabot alert") {
		t.Fatalf("non-security reason = %q", plan.Items[2].Reason)
	}
}

func TestBuildPlacesDevelopmentDependencies(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		classification dependabot.Classification
		wantBucket     Bucket
		wantReason     string
	}{
		{
			name:           "development dependency without a keyword",
			classification: dependabot.Classification{ChangeKind: dependabot.ChangeMinor, DependencyType: dependabot.DependencyDevelopment, DeveloperTooling: true},
			wantBucket:     BucketDevTooling,
			wantReason:     "development dependency",
		},
		{
			name: "development dependency with a keyword",
			classification: dependabot.Classification{
				ChangeKind: dependabot.ChangePatch, DependencyType: dependabot.DependencyDevelopment, DeveloperTooling: true, DevToolingKeywords: []string{"ruff"},
			},
			wantBucket: BucketDevTooling,
			wantReason: "development dependency; matched developer tooling keyword(s): ruff",
		},
		{
			name: "production dependency with a keyword",
			classification: dependabot.Classification{
				ChangeKind: dependabot.ChangePatch, DependencyType: dependabot.DependencyProduction, DeveloperTooling: true, DevToolingKeywords: []string{"golangci-lint"},
			},
			wantBucket: BucketDevTooling,
			wantReason: "matched developer tooling keyword(s): golangci-lint",
		},
		{
			name: "major development dependency",
			classification: dependabot.Classification{
				ChangeKind: dependabot.ChangeMajor, PreviousVersion: "8.0.0", NextVersion: "9.0.0", DependencyType: dependabot.DependencyDevelopment, DeveloperTooling: true,
			},
			wantBucket: BucketMajor,
			wantReason: "major update from 8.0.0 to 9.0.0 sorts last",
		},
		{
			name: "grouped development dependencies",
			classification: dependabot.Classification{
				Grouped: true, DependencyType: dependabot.DependencyDevelopment, DeveloperTooling: true, DevToolingKeywords: []string{"pytest"},
			},
			wantBucket: BucketDevTooling,
			wantReason: "grouped update of development dependencies only",
		},
		{
			name: "grouped development dependencies with a major bump",
			classification: dependabot.Classification{
				Grouped: true, ContainsMajorUpdate: true, DependencyType: dependabot.DependencyDevelopment, DeveloperTooling: true,
			},
			wantBucket: BucketMajor,
			wantReason: "contains at least one major version bump; sorts last",
		},
		{
			name: "grouped mixed dependency types",
			classification: dependabot.Classification{
				Grouped: true, DependencyType: dependabot.DependencyProduction, DeveloperTooling: true, DevToolingKeywords: []string{"pytest"},
			},
			wantBucket: BucketGrouped,
			wantReason: "grouped update sorts after simple low-risk updates",
		},
		{
			name:           "grouped unknown dependency types",
			classification: dependabot.Classification{Grouped: true, DependencyType: dependabot.DependencyUnknown},
			wantBucket:     BucketGrouped,
			wantReason:     "grouped update sorts after simple low-risk updates",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			plan := Build([]dependabot.PR{newPR(1, test.name, test.classification)})
			item := plan.Items[0]
			if item.Bucket != test.wantBucket || item.Reason != test.wantReason {
				t.Fatalf("bucket, reason = %q, %q; want %q, %q", item.Bucket, item.Reason, test.wantBucket, test.wantReason)
			}
		})
	}
}

func TestBuildOrdersFormerInfraKeywordsByChangeKind(t *testing.T) {
	t.Parallel()

	normalize := func(number int, title, headRef string) dependabot.PR {
		t.Helper()
		pr, ok := dependabot.Normalize(dependabot.RawPR{
			Number: number, Title: title, HeadRef: headRef, Author: "dependabot[bot]",
		})
		if !ok {
			t.Fatalf("Normalize(%q) ok = false", title)
		}
		return pr
	}

	plan := Build([]dependabot.PR{
		normalize(3, "Bump @aws-sdk/client-s3 from 3.600.0 to 3.600.1", "dependabot/npm_and_yarn/aws-sdk/client-s3-3.600.1"),
		normalize(2, "Bump lodash from 4.17.21 to 4.18.0", "dependabot/npm_and_yarn/lodash-4.18.0"),
		normalize(1, "Bump docker/login-action from 3.0.0 to 3.1.0", "dependabot/github_actions/docker/login-action-3.1.0"),
	})

	got := make([]string, 0, len(plan.Items))
	for _, item := range plan.Items {
		got = append(got, fmt.Sprintf("#%d %s", item.PR.Number, item.Bucket))
	}
	want := []string{"#1 ci", "#3 patch", "#2 minor"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan = %v, want %v", got, want)
	}
}

func TestBuildOrdersNonReleasingBeforeUnknownBeforeReleasing(t *testing.T) {
	t.Parallel()

	plan := Build([]dependabot.PR{
		newPR(1, "fix(deps): bump alpha from 1.0.0 to 1.0.1", dependabot.Classification{ChangeKind: dependabot.ChangePatch, ReleaseImpact: dependabot.ReleaseReleasing}),
		newPR(2, "Bump beta from 1.0.0 to 1.1.0", dependabot.Classification{ChangeKind: dependabot.ChangeMinor, ReleaseImpact: dependabot.ReleaseUnknown}),
		newPR(3, "build(deps)!: bump gamma from 1.0.0 to 2.0.0", dependabot.Classification{ChangeKind: dependabot.ChangeMajor, ReleaseImpact: dependabot.ReleaseReleasing}),
		newPR(4, "build(deps): bump delta from 1.0.0 to 2.0.0", dependabot.Classification{ChangeKind: dependabot.ChangeMajor, ReleaseImpact: dependabot.ReleaseNonReleasing}),
		newPR(5, "ci(actions): bump epsilon from 4.0.0 to 4.0.1", dependabot.Classification{ChangeKind: dependabot.ChangePatch, CI: true, Ecosystem: "github-actions", ReleaseImpact: dependabot.ReleaseNonReleasing}),
	})

	// Each release-impact group keeps bucket order: non-releasing ci (5) then non-releasing major (4),
	// then the unknown minor (2), then releasing patch (1) before releasing major (3).
	got := planNumbers(plan)
	want := []int{5, 4, 2, 1, 3}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %#v, want %#v", got, want)
	}
}

func TestBuildPutsNonReleasingMajorBeforeReleasingPatch(t *testing.T) {
	t.Parallel()

	plan := Build([]dependabot.PR{
		newPR(1, "fix(deps): bump alpha from 1.0.0 to 1.0.1", dependabot.Classification{ChangeKind: dependabot.ChangePatch, ReleaseImpact: dependabot.ReleaseReleasing}),
		newPR(2, "build(deps): bump beta from 1.0.0 to 2.0.0", dependabot.Classification{ChangeKind: dependabot.ChangeMajor, ReleaseImpact: dependabot.ReleaseNonReleasing}),
	})

	got := planNumbers(plan)
	want := []int{2, 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %#v, want %#v", got, want)
	}
	if plan.Items[0].Bucket != BucketMajor {
		t.Fatalf("non-releasing major bucket = %q, want %q", plan.Items[0].Bucket, BucketMajor)
	}
}

func TestBuildKeepsSecurityWithinReleaseImpactGroup(t *testing.T) {
	t.Parallel()

	critical := dependabot.SecurityStatus{Update: true, Severity: "critical"}
	plan := Build([]dependabot.PR{
		newPR(1, "fix(deps): bump alpha from 1.0.0 to 1.0.1", dependabot.Classification{ChangeKind: dependabot.ChangePatch, ReleaseImpact: dependabot.ReleaseReleasing, Security: critical}),
		newPR(2, "build(deps): bump beta from 1.0.0 to 1.0.1", dependabot.Classification{ChangeKind: dependabot.ChangePatch, ReleaseImpact: dependabot.ReleaseNonReleasing}),
	})

	got := planNumbers(plan)
	want := []int{2, 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %#v, want %#v: a releasing critical update must follow a non-releasing PR", got, want)
	}
}

func TestBuildWithoutCommitTypesKeepsBucketOrder(t *testing.T) {
	t.Parallel()

	plan := Build([]dependabot.PR{
		newPR(3, "Bump gamma from 1.0.0 to 2.0.0", dependabot.Classification{ChangeKind: dependabot.ChangeMajor, ReleaseImpact: dependabot.ReleaseUnknown}),
		newPR(2, "Bump beta from 1.0.0 to 1.1.0", dependabot.Classification{ChangeKind: dependabot.ChangeMinor, ReleaseImpact: dependabot.ReleaseUnknown}),
		newPR(1, "Bump alpha from 1.0.0 to 1.0.1", dependabot.Classification{ChangeKind: dependabot.ChangePatch, ReleaseImpact: dependabot.ReleaseUnknown}),
	})

	got := planNumbers(plan)
	want := []int{1, 2, 3}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %#v, want %#v", got, want)
	}
}
