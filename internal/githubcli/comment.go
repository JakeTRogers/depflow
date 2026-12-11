package githubcli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/JakeTRogers/depflow/internal/repo"
)

// CommentOnPR posts a comment on the given pull request.
func (c *client) CommentOnPR(ctx context.Context, repository repo.Repository, number int, body string) error {
	args := []string{
		"pr",
		"comment",
		strconv.Itoa(number),
		"--body",
		body,
	}
	args = append(args, repository.RepoArgs()...)

	if _, err := c.exec.Run(ctx, args...); err != nil {
		return fmt.Errorf("commenting on pull request #%d: %w", number, err)
	}

	return nil
}
