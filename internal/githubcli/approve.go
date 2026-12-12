package githubcli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// ApprovePullRequest submits an approval review for the PR.
func (c *client) ApprovePullRequest(ctx context.Context, repository repo.Repository, number int) error {
	args := []string{
		"pr",
		"review",
		strconv.Itoa(number),
		"--approve",
	}
	args = append(args, repository.RepoArgs()...)

	if _, err := c.exec.Run(ctx, args...); err != nil {
		return fmt.Errorf("approving pull request #%d: %w", number, err)
	}

	return nil
}
