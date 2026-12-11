package executor

import (
	"fmt"
	"testing"

	"github.com/JakeTRogers/depflow/internal/planner"
)

func TestResultRemaining(t *testing.T) {
	t.Parallel()

	plan := planOf(1, 2, 3, 4)
	// processed records each PR number's outcome, in the order Run reached them.
	processed := func(outcomes ...Outcome) *Result {
		result := &Result{}
		for i, outcome := range outcomes {
			result.Processed = append(result.Processed, PRResult{Item: plan.Items[i], Outcome: outcome})
		}
		return result
	}

	tests := []struct {
		name             string
		result           *Result
		wantSetAside     string
		wantNotAttempted string
	}{
		{
			name:             "no result leaves every PR not attempted",
			result:           nil,
			wantSetAside:     "[]",
			wantNotAttempted: "[1 2 3 4]",
		},
		{
			name:             "run stopped by a failure",
			result:           processed(OutcomeMerged, OutcomeFailed),
			wantSetAside:     "[2]",
			wantNotAttempted: "[3 4]",
		},
		{
			name:             "run that set PRs aside and finished",
			result:           processed(OutcomeFailed, OutcomeClosedDuringRun, OutcomeFailed, OutcomeMerged),
			wantSetAside:     "[1 3]",
			wantNotAttempted: "[]",
		},
		{
			name:             "merged PR whose post-merge CI failed",
			result:           processed(OutcomeMerged, OutcomeMergedPostMergeCIFailed),
			wantSetAside:     "[]",
			wantNotAttempted: "[3 4]",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			setAside, notAttempted := tc.result.Remaining(plan)
			if got := numbers(setAside); got != tc.wantSetAside {
				t.Errorf("set aside = %s, want %s", got, tc.wantSetAside)
			}
			if got := numbers(notAttempted); got != tc.wantNotAttempted {
				t.Errorf("not attempted = %s, want %s", got, tc.wantNotAttempted)
			}
		})
	}
}

// numbers lists the PR numbers of items.
func numbers(items []planner.PlannedPR) string {
	numbers := make([]int, 0, len(items))
	for _, item := range items {
		numbers = append(numbers, item.PR.Number)
	}
	return fmt.Sprint(numbers)
}
