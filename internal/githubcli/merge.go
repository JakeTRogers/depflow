package githubcli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/JakeTRogers/depflow/internal/config"
	"github.com/JakeTRogers/depflow/internal/repo"
)

// MergePullRequest merges the PR using the selected method and deletes the head branch. A
// non-empty headSHA makes GitHub reject the merge if the head commit has moved since it was
// verified.
func (c *client) MergePullRequest(ctx context.Context, repository repo.Repository, number int, admin bool, method, headSHA string) error {
	if err := config.ValidateMethod(method); err != nil {
		return err
	}
	args := []string{
		"pr",
		"merge",
		strconv.Itoa(number),
		"--" + method,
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
		return fmt.Errorf("merging pull request #%d: %w", number, err)
	}

	return nil
}
