package planfile

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// openPRs are the open Dependabot PRs of github.com/owner/repo: #10 is now a patch update, #11
// minor, #12 major and #13 a GitHub Actions update.
var openPRs = []dependabot.PR{
	{Number: 10, Title: "Bump lodash from 4.17.20 to 4.17.21", Classification: dependabot.Classification{ChangeKind: dependabot.ChangePatch}},
	{Number: 11, Title: "Bump cobra from 1.9.0 to 1.10.0", Classification: dependabot.Classification{ChangeKind: dependabot.ChangeMinor}},
	{Number: 12, Title: "Bump react from 17.0.2 to 18.0.0", Classification: dependabot.Classification{ChangeKind: dependabot.ChangeMajor}},
	{Number: 13, Title: "Bump actions/checkout from 4.1.0 to 4.2.0", Classification: dependabot.Classification{CI: true, ChangeKind: dependabot.ChangeMinor, Ecosystem: "github-actions"}},
}

func parsePlan(t *testing.T, lines ...string) File {
	t.Helper()

	file, err := Parse(strings.NewReader(strings.Join(lines, "\n")))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	return file
}

func planNumbers(plan planner.Plan) []int {
	numbers := make([]int, 0, len(plan.Items))
	for _, item := range plan.Items {
		numbers = append(numbers, item.PR.Number)
	}
	return numbers
}

func TestResolveProcessesPicksInFileOrder(t *testing.T) {
	t.Parallel()

	file := parsePlan(t, "repo github.com/owner/repo", "pick #11 [minor]", "skip #13", "pick #10 [patch]")
	res, err := Resolve(file, repo.MustParse("github.com/owner/repo", ""), openPRs)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}

	if got, want := planNumbers(res.Plan), []int{11, 10}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Plan = %v, want %v", got, want)
	}
	if res.Picked != 2 {
		t.Fatalf("Picked = %d, want 2", res.Picked)
	}
	if got := fmt.Sprint(res.NotProcessed, res.Drifted, res.Blocked); got != "[] [] []" {
		t.Fatalf("NotProcessed, Drifted, Blocked = %s, want none", got)
	}
}

func TestResolveRequiresTheFileToBeForTheTargetRepository(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		repoLine string
		target   string
		wantErr  string
	}{
		{name: "host-qualified line on the target host", repoLine: "github.com/owner/repo", target: "github.com/owner/repo"},
		{name: "letter case differs", repoLine: "GitHub.com/Owner/Repo", target: "github.com/owner/repo"},
		{name: "line without a host matches on owner and name", repoLine: "Owner/Repo", target: "ghe.example.com/owner/repo"},
		{
			name:     "line without a host, name differs",
			repoLine: "owner/other",
			target:   "github.com/owner/repo",
			wantErr:  "plan file is for owner/other but the target repository is github.com/owner/repo; rerun with --repo owner/other or regenerate the plan",
		},
		{
			name:     "line without a host, owner differs",
			repoLine: "someone/repo",
			target:   "ghe.example.com/owner/repo",
			wantErr:  "plan file is for someone/repo but the target repository is ghe.example.com/owner/repo; rerun with --repo someone/repo or regenerate the plan",
		},
		{
			name:     "host differs",
			repoLine: "github.com/owner/repo",
			target:   "ghe.example.com/owner/repo",
			wantErr:  "plan file is for github.com/owner/repo but the target repository is ghe.example.com/owner/repo; rerun with --repo github.com/owner/repo or regenerate the plan",
		},
		{
			name:     "unparseable line",
			repoLine: "a/b/c/d",
			target:   "github.com/owner/repo",
			wantErr:  `plan file repo line: invalid repository "a/b/c/d" (want [HOST/]OWNER/REPO)`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			file := parsePlan(t, "repo "+test.repoLine, "pick #10 [patch]")
			res, err := Resolve(file, repo.MustParse(test.target, ""), openPRs)
			if test.wantErr != "" {
				if err == nil || err.Error() != test.wantErr {
					t.Fatalf("Resolve() error = %v, want %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			if got, want := planNumbers(res.Plan), []int{10}; !reflect.DeepEqual(got, want) {
				t.Fatalf("Plan = %v, want %v", got, want)
			}
		})
	}
}

func TestResolveAppliesThePickRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		lines            []string
		wantPlan         []int
		wantPicked       int
		wantNotProcessed []int
		wantDrifted      []BucketDrift
		wantBlocked      []BucketDrift
		wantUnlisted     int
	}{
		{
			name:             "a pick that is not an open Dependabot PR is not processed",
			lines:            []string{"pick #99 [patch] merged since planning", "pick #10 [patch]", "pick #98"},
			wantPlan:         []int{10},
			wantPicked:       3,
			wantNotProcessed: []int{99, 98},
			wantUnlisted:     3,
		},
		{
			name:         "drift proceeds",
			lines:        []string{"pick #11 [patch] was patch when planned", "pick #10 [patch]"},
			wantPlan:     []int{11, 10},
			wantPicked:   2,
			wantDrifted:  []BucketDrift{{Number: 11, Was: planner.BucketPatch, Now: planner.BucketMinor}},
			wantUnlisted: 2,
		},
		{
			name:         "drift to major is blocked",
			lines:        []string{"pick #12 [minor] react", "pick #10 [patch]"},
			wantPlan:     []int{10},
			wantPicked:   2,
			wantBlocked:  []BucketDrift{{Number: 12, Was: planner.BucketMinor, Now: planner.BucketMajor}},
			wantUnlisted: 2,
		},
		{
			name:         "a pick recorded as major is allowed through",
			lines:        []string{"pick #12 [major] react", "pick #10 [patch]"},
			wantPlan:     []int{12, 10},
			wantPicked:   2,
			wantUnlisted: 2,
		},
		{
			name:         "bucket names in any letter case",
			lines:        []string{"pick #12 [Major] react", "pick #11 [MINOR]", "pick #10 [Minor]"},
			wantPlan:     []int{12, 11, 10},
			wantPicked:   3,
			wantDrifted:  []BucketDrift{{Number: 10, Was: planner.BucketMinor, Now: planner.BucketPatch}},
			wantUnlisted: 1,
		},
		{
			name:         "a pick with no recorded bucket gets no drift check",
			lines:        []string{"pick #12 react", "p 10"},
			wantPlan:     []int{12, 10},
			wantPicked:   2,
			wantUnlisted: 2,
		},
		{
			name:         "an unrecognised bucket name drifts and still runs",
			lines:        []string{"pick #10 [infra-sensitive] lodash", "pick #13 [ci]"},
			wantPlan:     []int{10, 13},
			wantPicked:   2,
			wantDrifted:  []BucketDrift{{Number: 10, Was: planner.Bucket("infra-sensitive"), Now: planner.BucketPatch}},
			wantUnlisted: 2,
		},
		{
			name:         "an unrecognised bucket name that is now major is blocked",
			lines:        []string{"pick #12 [Infra-Sensitive] react", "pick #10 [patch]"},
			wantPlan:     []int{10},
			wantPicked:   2,
			wantBlocked:  []BucketDrift{{Number: 12, Was: planner.Bucket("infra-sensitive"), Now: planner.BucketMajor}},
			wantUnlisted: 2,
		},
		{
			name:       "skip lines count as listed",
			lines:      []string{"skip #10", "skip #11", "drop #12", "skip #13"},
			wantPlan:   []int{},
			wantPicked: 0,
		},
		{
			name:         "every open PR unlisted",
			lines:        []string{"skip #99"},
			wantPlan:     []int{},
			wantUnlisted: 4,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			file := parsePlan(t, append([]string{"repo github.com/owner/repo"}, test.lines...)...)
			res, err := Resolve(file, repo.MustParse("github.com/owner/repo", ""), openPRs)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}

			if got := planNumbers(res.Plan); !reflect.DeepEqual(got, test.wantPlan) {
				t.Fatalf("Plan = %v, want %v", got, test.wantPlan)
			}
			if res.Picked != test.wantPicked {
				t.Fatalf("Picked = %d, want %d", res.Picked, test.wantPicked)
			}
			if !reflect.DeepEqual(res.NotProcessed, test.wantNotProcessed) {
				t.Fatalf("NotProcessed = %v, want %v", res.NotProcessed, test.wantNotProcessed)
			}
			if !reflect.DeepEqual(res.Drifted, test.wantDrifted) {
				t.Fatalf("Drifted = %+v, want %+v", res.Drifted, test.wantDrifted)
			}
			if !reflect.DeepEqual(res.Blocked, test.wantBlocked) {
				t.Fatalf("Blocked = %+v, want %+v", res.Blocked, test.wantBlocked)
			}
			if res.Unlisted != test.wantUnlisted {
				t.Fatalf("Unlisted = %d, want %d", res.Unlisted, test.wantUnlisted)
			}
		})
	}
}
