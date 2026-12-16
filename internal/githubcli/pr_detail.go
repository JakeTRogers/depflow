package githubcli

import (
	"context"
	"strconv"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// PRDetail captures the detailed PR state needed for execute operations.
type PRDetail struct {
	Number            int           `json:"number"`
	Title             string        `json:"title"`
	State             string        `json:"state"`
	Mergeable         string        `json:"mergeable"`
	MergeCommit       MergeCommit   `json:"mergeCommit"`
	HeadRefName       string        `json:"headRefName"`
	HeadRefOid        string        `json:"headRefOid"`
	BaseRefName       string        `json:"baseRefName"`
	StatusCheckRollup []StatusCheck `json:"statusCheckRollup"`
}

// MergeCommit represents the merge commit attached to a merged PR.
type MergeCommit struct {
	OID string `json:"oid"`
}

// StatusCheck represents a single CI status check from the PR's statusCheckRollup.
type StatusCheck struct {
	Name       string `json:"name"`
	Context    string `json:"context"`
	State      string `json:"state"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

// ViewPullRequest returns detailed PR state including mergeability and check status.
func (c *client) ViewPullRequest(ctx context.Context, repository repo.Repository, number int) (PRDetail, error) {
	args := []string{
		"pr",
		"view",
		strconv.Itoa(number),
		"--json",
		"number,title,state,mergeable,mergeCommit,headRefName,headRefOid,baseRefName,statusCheckRollup",
	}
	args = append(args, repository.RepoArgs()...)

	var detail PRDetail
	if err := c.runJSON(ctx, &detail, args...); err != nil {
		return PRDetail{}, &OperationError{PR: number, Operation: "viewing the PR", Err: err}
	}

	return detail, nil
}
