package githubcli

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

func TestCommentOnPRReturnsTheNewCommentsID(t *testing.T) {
	t.Parallel()

	executor := &stubExecutor{output: []byte(`{"id":2147483648123}`)}
	client := newClient(executor)

	id, err := client.CommentOnPR(context.Background(), repo.MustParse("github.example.com/owner/repo", ""), 42, "@dependabot rebase")
	if err != nil {
		t.Fatalf("CommentOnPR() error = %v", err)
	}
	if id != 2147483648123 {
		t.Fatalf("CommentOnPR() = %d, want 2147483648123", id)
	}

	// The body goes as a raw field, so gh never reads a body that starts with @ from a file.
	wantArgs := []string{
		"api",
		"repos/owner/repo/issues/42/comments",
		"--hostname",
		"github.example.com",
		"--method",
		"POST",
		"--raw-field",
		"body=@dependabot rebase",
		"--jq",
		"{id: .id}",
	}
	if len(executor.calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(executor.calls))
	}
	if !reflect.DeepEqual(executor.calls[0], wantArgs) {
		t.Fatalf("args = %#v, want %#v", executor.calls[0], wantArgs)
	}
}

func TestCommentOnPRFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		repository repo.Repository
		executor   *stubExecutor
		want       string
		wantCalls  int
	}{
		{
			name:       "gh fails",
			repository: ownerRepo,
			executor:   &stubExecutor{err: errors.New("boom")},
			want:       "commenting on pull request #42: running gh api repos/owner/repo/issues/42/comments: boom",
			wantCalls:  1,
		},
		{
			name:       "no comment ID returned",
			repository: ownerRepo,
			executor:   &stubExecutor{output: []byte(`{"id":null}`)},
			want:       "commenting on pull request #42: GitHub returned no comment ID",
			wantCalls:  1,
		},
		{
			name:     "no repository",
			executor: &stubExecutor{},
			want:     "commenting on pull request #42: no repository given",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := newClient(tc.executor).CommentOnPR(context.Background(), tc.repository, 42, "@dependabot rebase")
			if err == nil || err.Error() != tc.want {
				t.Fatalf("CommentOnPR() error = %v, want %q", err, tc.want)
			}
			if len(tc.executor.calls) != tc.wantCalls {
				t.Fatalf("gh calls = %v, want %d", tc.executor.calls, tc.wantCalls)
			}
		})
	}
}

func TestListCommentReactions(t *testing.T) {
	t.Parallel()

	executor := &stubExecutor{output: []byte(`[{"content":"+1","user":"dependabot[bot]"},{"content":"eyes","user":null}]`)}
	client := newClient(executor)

	reactions, err := client.ListCommentReactions(context.Background(), ownerRepo, 2147483648123)
	if err != nil {
		t.Fatalf("ListCommentReactions() error = %v", err)
	}
	// A reaction from a deleted account has no user.
	want := []Reaction{{Content: "+1", User: "dependabot[bot]"}, {Content: "eyes"}}
	if !reflect.DeepEqual(reactions, want) {
		t.Fatalf("ListCommentReactions() = %+v, want %+v", reactions, want)
	}

	wantArgs := []string{
		"api",
		"repos/owner/repo/issues/comments/2147483648123/reactions?per_page=100",
		"--hostname",
		"github.com",
		"--jq",
		"[.[] | {content: .content, user: .user.login}]",
	}
	if len(executor.calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(executor.calls))
	}
	if !reflect.DeepEqual(executor.calls[0], wantArgs) {
		t.Fatalf("args = %#v, want %#v", executor.calls[0], wantArgs)
	}
}

func TestListCommentReactionsFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		repository repo.Repository
		executor   *stubExecutor
		want       string
		wantCalls  int
	}{
		{
			name:       "gh fails",
			repository: ownerRepo,
			executor:   &stubExecutor{err: errors.New("boom")},
			want:       "reading reactions to comment 7: running gh api repos/owner/repo/issues/comments/7/reactions?per_page=100: boom",
			wantCalls:  1,
		},
		{
			name:     "no repository",
			executor: &stubExecutor{},
			want:     "reading reactions to comment 7: no repository given",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := newClient(tc.executor).ListCommentReactions(context.Background(), tc.repository, 7)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("ListCommentReactions() error = %v, want %q", err, tc.want)
			}
			if len(tc.executor.calls) != tc.wantCalls {
				t.Fatalf("gh calls = %v, want %d", tc.executor.calls, tc.wantCalls)
			}
		})
	}
}
