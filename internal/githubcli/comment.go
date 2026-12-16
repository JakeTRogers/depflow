package githubcli

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// Reaction is an emoji reaction to a comment.
type Reaction struct {
	// Content names the emoji, such as +1 or eyes.
	Content string `json:"content"`
	// User is the login of the account that reacted, such as dependabot[bot], or empty for a
	// deleted account.
	User string `json:"user"`
}

// CommentOnPR posts body as a comment on pull request number and returns the new comment's ID.
func (c *client) CommentOnPR(ctx context.Context, repository repo.Repository, number int, body string) (int64, error) {
	failed := func(err error) error {
		return &OperationError{PR: number, Operation: "commenting on the PR", Err: err}
	}
	args, err := apiArgs(repository, "issues/"+strconv.Itoa(number)+"/comments")
	if err != nil {
		return 0, failed(err)
	}
	// A raw field sends body as written; gh would read a typed field that starts with @ from a file.
	args = append(args, "--method", "POST", "--raw-field", "body="+body, "--jq", "{id: .id}")

	var comment struct {
		ID int64 `json:"id"`
	}
	if err := c.runJSON(ctx, &comment, args...); err != nil {
		return 0, failed(err)
	}
	if comment.ID == 0 {
		return 0, failed(errors.New("GitHub returned no comment ID"))
	}

	return comment.ID, nil
}

// ListCommentReactions lists the reactions to the PR or issue comment commentID.
func (c *client) ListCommentReactions(ctx context.Context, repository repo.Repository, commentID int64) ([]Reaction, error) {
	failed := func(err error) error {
		return &OperationError{Operation: fmt.Sprintf("reading reactions to comment %d", commentID), Err: err}
	}
	args, err := apiArgs(repository, "issues/comments/"+strconv.FormatInt(commentID, 10)+"/reactions?per_page=100")
	if err != nil {
		return nil, failed(err)
	}
	args = append(args, "--jq", "[.[] | {content: .content, user: .user.login}]")

	var reactions []Reaction
	if err := c.runJSON(ctx, &reactions, args...); err != nil {
		return nil, failed(err)
	}

	return reactions, nil
}
