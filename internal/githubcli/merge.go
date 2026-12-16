package githubcli

import (
	"context"
	"strconv"

	"github.com/JakeTRogers/depflow/v3/internal/merge"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// MergePullRequest merges the PR using the selected method and deletes the head branch. A
// non-empty headSHA makes GitHub reject the merge if the head commit has moved since it was
// verified.
func (c *client) MergePullRequest(ctx context.Context, repository repo.Repository, number int, admin bool, method merge.Method, headSHA string) error {
	if method.IsZero() {
		return &OperationError{PR: number, Operation: "merging the PR", Err: merge.ErrNoMethod}
	}
	args := []string{
		"pr",
		"merge",
		strconv.Itoa(number),
		// gh pr merge names each merge method's flag after the method.
		"--" + method.String(),
		"--delete-branch",
	}
	if headSHA != "" {
		args = append(args, "--match-head-commit", headSHA)
	}
	if admin {
		args = append(args, "--admin")
	}
	args = append(args, repository.RepoArgs()...)

	if _, err := c.exec.Run(ctx, args...); err != nil {
		return &OperationError{PR: number, Operation: "merging the PR", Err: err}
	}

	return nil
}
