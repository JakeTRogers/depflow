package githubcli

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

func TestFirstCommitMessagesReadsEachPullRequestsFirstCommit(t *testing.T) {
	t.Parallel()

	executor := &stubExecutor{output: []byte(`{"data":{"repository":{
		"pr7":{"commits":{"nodes":[{"commit":{"message":"Bump a\n\n---\nupdated-dependencies:\n- dependency-name: a\n  dependency-type: direct:development\n...\n"}}]}},
		"pr9":{"commits":{"nodes":[]}},
		"pr11":null
	}}}`)}
	client := newClient(executor)

	messages, err := client.FirstCommitMessages(context.Background(), ownerRepo, []int{7, 9, 11})
	if err != nil {
		t.Fatalf("FirstCommitMessages() error = %v", err)
	}

	want := map[int]string{7: "Bump a\n\n---\nupdated-dependencies:\n- dependency-name: a\n  dependency-type: direct:development\n...\n"}
	if !reflect.DeepEqual(messages, want) {
		t.Fatalf("messages = %#v, want %#v", messages, want)
	}
	if len(executor.calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(executor.calls))
	}
	args := executor.calls[0]
	if !reflect.DeepEqual(args[:2], []string{"api", "graphql"}) || !containsArgPair(args, "-f", "owner=owner") || !containsArgPair(args, "-f", "name=repo") {
		t.Fatalf("args = %#v, want gh api graphql with literal owner and name", args)
	}
	query := queryArg(t, args)
	for _, number := range []int{7, 9, 11} {
		if !strings.Contains(query, fmt.Sprintf("pr%d: pullRequest(number: %d) { commits(first: 1)", number, number)) {
			t.Fatalf("query %q does not ask for PR #%d's first commit", query, number)
		}
	}
}

func TestFirstCommitMessagesResolvesRepositoryArguments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		repo      repo.Repository
		wantPairs [][2]string
	}{
		{repo: ownerRepo, wantPairs: [][2]string{{"--hostname", "github.com"}, {"-f", "owner=owner"}, {"-f", "name=repo"}}},
		{repo: repo.MustParse("ghe.example.com/owner/repo", ""), wantPairs: [][2]string{{"--hostname", "ghe.example.com"}, {"-f", "owner=owner"}, {"-f", "name=repo"}}},
	}
	for _, test := range tests {
		t.Run(test.repo.String(), func(t *testing.T) {
			t.Parallel()

			executor := &stubExecutor{output: []byte(`{"data":{"repository":{}}}`)}
			if _, err := newClient(executor).FirstCommitMessages(context.Background(), test.repo, []int{1}); err != nil {
				t.Fatalf("FirstCommitMessages() error = %v", err)
			}
			for _, pair := range test.wantPairs {
				if !containsArgPair(executor.calls[0], pair[0], pair[1]) {
					t.Fatalf("args = %#v, want %s %s", executor.calls[0], pair[0], pair[1])
				}
			}
		})
	}
}

func TestFirstCommitMessagesBatchesWithinTheGraphQLNodeLimit(t *testing.T) {
	t.Parallel()

	numbers := make([]int, 0, 250)
	for number := 1; number <= 250; number++ {
		numbers = append(numbers, number)
	}
	executor := &stubExecutor{outputs: [][]byte{
		[]byte(`{"data":{"repository":{"pr1":{"commits":{"nodes":[{"commit":{"message":"first"}}]}}}}}`),
		[]byte(`{"data":{"repository":{"pr101":{"commits":{"nodes":[{"commit":{"message":"second"}}]}}}}}`),
		[]byte(`{"data":{"repository":{"pr250":{"commits":{"nodes":[{"commit":{"message":"third"}}]}}}}}`),
	}}

	messages, err := newClient(executor).FirstCommitMessages(context.Background(), ownerRepo, numbers)
	if err != nil {
		t.Fatalf("FirstCommitMessages() error = %v", err)
	}
	if want := map[int]string{1: "first", 101: "second", 250: "third"}; !reflect.DeepEqual(messages, want) {
		t.Fatalf("messages = %#v, want %#v", messages, want)
	}

	wantPerCall := []int{100, 100, 50}
	if len(executor.calls) != len(wantPerCall) {
		t.Fatalf("len(calls) = %d, want %d", len(executor.calls), len(wantPerCall))
	}
	for index, want := range wantPerCall {
		if got := strings.Count(queryArg(t, executor.calls[index]), "commits(first: 1)"); got != want {
			t.Fatalf("call %d asks for %d PRs, want %d", index, got, want)
		}
	}
}

func TestFirstCommitMessagesSkipsTheCallWithoutPullRequests(t *testing.T) {
	t.Parallel()

	executor := &stubExecutor{}
	messages, err := newClient(executor).FirstCommitMessages(context.Background(), ownerRepo, nil)
	if err != nil || len(messages) != 0 || len(executor.calls) != 0 {
		t.Fatalf("FirstCommitMessages(nil) = %v, %v with %d calls; want empty, nil, 0 calls", messages, err, len(executor.calls))
	}
}

func TestFirstCommitMessagesReportsErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		repo     repo.Repository
		executor *stubExecutor
		want     string
	}{
		{name: "gh failure", repo: ownerRepo, executor: &stubExecutor{err: errors.New("boom")}, want: "reading first commit messages: running gh api graphql: boom"},
		{name: "bad JSON", repo: ownerRepo, executor: &stubExecutor{output: []byte(`{`)}, want: "reading first commit messages: decoding gh api graphql JSON"},
		{name: "no repository", executor: &stubExecutor{}, want: "reading first commit messages: no repository given"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			_, err := newClient(test.executor).FirstCommitMessages(context.Background(), test.repo, []int{1})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want substring %q", err, test.want)
			}
		})
	}
}

func containsArgPair(args []string, flag, value string) bool {
	for index := 0; index+1 < len(args); index++ {
		if args[index] == flag && args[index+1] == value {
			return true
		}
	}
	return false
}

func queryArg(t *testing.T, args []string) string {
	t.Helper()

	for index := 0; index+1 < len(args); index++ {
		if args[index] == "-f" && strings.HasPrefix(args[index+1], "query=") {
			return strings.TrimPrefix(args[index+1], "query=")
		}
	}
	t.Fatalf("args = %#v, want a query field", args)
	return ""
}
