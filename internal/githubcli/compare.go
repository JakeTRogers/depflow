package githubcli

import (
	"context"
	"net/url"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// BranchComparison holds the result of comparing two branches.
type BranchComparison struct {
	BehindBy int `json:"behind_by"`
}

// CompareBranches compares head against base and returns how far behind it is.
func (c *client) CompareBranches(ctx context.Context, repository repo.Repository, base string, head string) (BranchComparison, error) {
	failed := func(err error) error {
		return &OperationError{Operation: "comparing branches " + base + "..." + head, Err: err}
	}
	args, err := apiArgs(repository, "compare/"+url.PathEscape(base)+"..."+url.PathEscape(head))
	if err != nil {
		return BranchComparison{}, failed(err)
	}
	args = append(args, "--jq", "{behind_by: .behind_by}")

	var result BranchComparison
	if err := c.runJSON(ctx, &result, args...); err != nil {
		return BranchComparison{}, failed(err)
	}

	return result, nil
}
