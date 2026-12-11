package githubcli

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/merge"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

func TestMergePullRequest(t *testing.T) {
	t.Parallel()

	executor := &stubExecutor{}
	client := newClient(executor)

	err := client.MergePullRequest(context.Background(), repo.Repository{}, 42, false, merge.MustParseMethod("merge"), "")
	if err != nil {
		t.Fatalf("MergePullRequest() error = %v", err)
	}

	wantArgs := []string{
		"pr",
		"merge",
		"42",
		"--merge",
		"--delete-branch",
	}
	if len(executor.calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(executor.calls))
	}
	if !reflect.DeepEqual(executor.calls[0], wantArgs) {
		t.Fatalf("args = %#v, want %#v", executor.calls[0], wantArgs)
	}
}

func TestMergePullRequestWithRepo(t *testing.T) {
	t.Parallel()

	executor := &stubExecutor{}
	client := newClient(executor)

	err := client.MergePullRequest(context.Background(), ownerRepo, 42, false, merge.MustParseMethod("merge"), "")
	if err != nil {
		t.Fatalf("MergePullRequest() error = %v", err)
	}

	wantArgs := []string{
		"pr",
		"merge",
		"42",
		"--merge",
		"--delete-branch",
		"--repo",
		"github.com/owner/repo",
	}
	if len(executor.calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(executor.calls))
	}
	if !reflect.DeepEqual(executor.calls[0], wantArgs) {
		t.Fatalf("args = %#v, want %#v", executor.calls[0], wantArgs)
	}
}

func TestMergePullRequestWithAdminAndRepo(t *testing.T) {
	t.Parallel()

	executor := &stubExecutor{}
	client := newClient(executor)

	err := client.MergePullRequest(context.Background(), ownerRepo, 42, true, merge.MustParseMethod("merge"), "")
	if err != nil {
		t.Fatalf("MergePullRequest() error = %v", err)
	}

	wantArgs := []string{
		"pr",
		"merge",
		"42",
		"--merge",
		"--delete-branch",
		"--admin",
		"--repo",
		"github.com/owner/repo",
	}
	if len(executor.calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(executor.calls))
	}
	if !reflect.DeepEqual(executor.calls[0], wantArgs) {
		t.Fatalf("args = %#v, want %#v", executor.calls[0], wantArgs)
	}
}

func TestMergePullRequestWrapsErrors(t *testing.T) {
	t.Parallel()

	client := newClient(&stubExecutor{err: errors.New("boom")})

	err := client.MergePullRequest(context.Background(), repo.Repository{}, 42, false, merge.MustParseMethod("merge"), "")
	if err == nil {
		t.Fatal("MergePullRequest() error = nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "merging pull request #42") {
		t.Fatalf("error %q does not include context", err)
	}
}

func TestMergePullRequestMatchesHeadCommit(t *testing.T) {
	t.Parallel()

	executor := &stubExecutor{}
	client := newClient(executor)

	err := client.MergePullRequest(context.Background(), ownerRepo, 42, false, merge.MustParseMethod("squash"), "abc123")
	if err != nil {
		t.Fatalf("MergePullRequest() error = %v", err)
	}

	wantArgs := []string{
		"pr",
		"merge",
		"42",
		"--squash",
		"--delete-branch",
		"--match-head-commit",
		"abc123",
		"--repo",
		"github.com/owner/repo",
	}
	if len(executor.calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(executor.calls))
	}
	if !reflect.DeepEqual(executor.calls[0], wantArgs) {
		t.Fatalf("args = %#v, want %#v", executor.calls[0], wantArgs)
	}
}
