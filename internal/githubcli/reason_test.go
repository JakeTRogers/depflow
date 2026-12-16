package githubcli

import (
	"context"
	"errors"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/merge"
)

// TestReasonNamesTheOperation fails each operation of a run, and checks that Reason gives the
// operation and what gh said, without the PR and without the gh command behind the operation.
func TestReasonNamesTheOperation(t *testing.T) {
	t.Parallel()

	squash := merge.MustParseMethod("squash")
	operations := []struct {
		want string
		run  func(*client) error
	}{
		{want: "viewing the PR", run: func(c *client) error {
			_, err := c.ViewPullRequest(t.Context(), ownerRepo, 42)
			return err
		}},
		{want: "approving the PR", run: func(c *client) error { return c.ApprovePullRequest(t.Context(), ownerRepo, 42) }},
		{want: "merging the PR", run: func(c *client) error { return c.MergePullRequest(t.Context(), ownerRepo, 42, false, squash, "") }},
		{want: "checking merge policy", run: func(c *client) error { return c.CheckMergeAllowed(t.Context(), ownerRepo, 42, squash) }},
		{want: "commenting on the PR", run: func(c *client) error {
			_, err := c.CommentOnPR(t.Context(), ownerRepo, 42, "@dependabot rebase")
			return err
		}},
		{want: "reading reactions to comment 7", run: func(c *client) error {
			_, err := c.ListCommentReactions(t.Context(), ownerRepo, 7)
			return err
		}},
		{want: "listing workflow runs for branch main", run: func(c *client) error {
			_, err := c.ListWorkflowRuns(t.Context(), ownerRepo, "main")
			return err
		}},
		{want: "comparing branches main...feature", run: func(c *client) error {
			_, err := c.CompareBranches(t.Context(), ownerRepo, "main", "feature")
			return err
		}},
	}
	for _, operation := range operations {
		t.Run(operation.want, func(t *testing.T) {
			t.Parallel()

			const said = "GraphQL: Resource not accessible (HTTP 403)"
			failing := newClient(&stubExecutor{err: &commandError{err: errors.New("exit status 1"), output: said}})
			err := operation.run(failing)
			if got, want := Reason(err), operation.want+": "+said; got != want {
				t.Errorf("Reason(%q) = %q, want %q", err, got, want)
			}
		})
	}
}

// TestReasonWithoutAWordFromGitHub covers a gh that fails without a message, and one that is cut off.
func TestReasonWithoutAWordFromGitHub(t *testing.T) {
	t.Parallel()

	tests := []struct {
		err  error
		want string
	}{
		{err: &commandError{err: errors.New("exit status 1")}, want: "approving the PR: exit status 1"},
		{err: context.DeadlineExceeded, want: "approving the PR: GitHub took too long to answer"},
	}
	for _, test := range tests {
		err := newClient(&stubExecutor{err: test.err}).ApprovePullRequest(t.Context(), ownerRepo, 42)
		if got := Reason(err); got != test.want {
			t.Errorf("Reason(%q) = %q, want %q", err, got, test.want)
		}
	}
}

func TestReasonOfAnAnswerThatDoesNotDo(t *testing.T) {
	t.Parallel()

	policy := func(queue string) string {
		return `{"data":{"repository":{"url":"https://github.com/owner/repo","mergeCommitAllowed":false,"squashMergeAllowed":true,"rebaseMergeAllowed":true,"pullRequest":{"isMergeQueueEnabled":` + queue + `}}}}`
	}
	tests := []struct {
		name   string
		answer string
		method string
		want   string
	}{
		{name: "merge queue", answer: policy("true"), method: "squash", want: "targets a merge-queue-enabled branch: queue-managed merging is not supported by depflow (including --admin)"},
		{name: "no queue status", answer: policy("null"), method: "squash", want: "checking merge policy: GitHub did not return merge queue status"},
		{name: "method disabled", answer: policy("false"), method: "merge", want: `merge method "merge" is disabled for github.com/owner/repo; repository-enabled methods: squash, rebase`},
		{name: "error in the answer", answer: `{"errors":[{"message":"Could not resolve to a PullRequest"}]}`, method: "squash", want: "checking merge policy: Could not resolve to a PullRequest"},
		{name: "not JSON", answer: `<html>`, method: "squash", want: "checking merge policy: invalid character '<' looking for beginning of value"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			err := newClient(&stubExecutor{output: []byte(test.answer)}).CheckMergeAllowed(t.Context(), ownerRepo, 42, merge.MustParseMethod(test.method))
			if err == nil {
				t.Fatal("CheckMergeAllowed() error = nil, want one")
			}
			if got := Reason(err); got != test.want {
				t.Fatalf("Reason(%q) = %q, want %q", err, got, test.want)
			}
		})
	}

	if got := Reason(errors.New("boom")); got != "boom" {
		t.Errorf("Reason() of another error = %q, want its text", got)
	}
}
