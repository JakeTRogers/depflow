package githubcli

import (
	"context"
	"fmt"
	"net/url"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// BranchComparison holds the result of comparing two branches.
type BranchComparison struct {
	BehindBy int `json:"behind_by"`
}

// CompareBranches compares head against base and returns how far behind it is.
func (c *client) CompareBranches(ctx context.Context, repository repo.Repository, base string, head string) (BranchComparison, error) {
	args, err := apiArgs(repository, "compare/"+url.PathEscape(base)+"..."+url.PathEscape(head))
	if err != nil {
		return BranchComparison{}, fmt.Errorf("comparing branches %s...%s: %w", base, head, err)
	}
	args = append(args, "--jq", "{behind_by: .behind_by}")

	var result BranchComparison
	if err := c.runJSON(ctx, &result, args...); err != nil {
		return BranchComparison{}, fmt.Errorf("comparing branches %s...%s: %w", base, head, err)
	}

	return result, nil
}
