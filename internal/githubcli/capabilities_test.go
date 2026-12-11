// Tests for repository policies and selected merge arguments.
package githubcli

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/internal/repo"
)

func TestMergeMethods(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"merge", "squash", "rebase", "", "--admin"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			exec := &stubExecutor{}
			err := newClient(exec).MergePullRequest(context.Background(), acmeTool, 42, true, method, "")
			valid := method == "merge" || method == "squash" || method == "rebase"
			if !valid {
				if err == nil || len(exec.calls) != 0 {
					t.Fatalf("invalid method: %v, %v", err, exec.calls)
				}
				return
			}
			want := []string{"pr", "merge", "42", "--" + method, "--delete-branch", "--admin", "--repo", "git.example.com/acme/tool"}
			if err != nil || !reflect.DeepEqual(exec.calls, [][]string{want}) {
				t.Fatalf("%v, %v", exec.calls, err)
			}
		})
	}
}

func TestReadMergeCapabilities(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		data string
		want []string
		fail bool
	}{
		{`{"url":"https://git.example.com/acme/tool","mergeCommitAllowed":false,"squashMergeAllowed":true,"rebaseMergeAllowed":true}`, []string{"squash", "rebase"}, false},
		{`{"url":"https://github.com/acme/tool","mergeCommitAllowed":false,"squashMergeAllowed":false,"rebaseMergeAllowed":false}`, nil, false},
		{`{"url":"https://github.com/acme/tool","squashMergeAllowed":true}`, nil, true},
		{`{}`, nil, true}, {`broken`, nil, true},
	} {
		exec := &stubExecutor{output: []byte(test.data)}
		caps, err := newClient(exec).ReadMergeCapabilities(context.Background(), acmeTool)
		if (err != nil) != test.fail || !reflect.DeepEqual(caps.Methods, test.want) {
			t.Fatalf("%s: %+v, %v", test.data, caps, err)
		}
		if want := []string{"repo", "view", "git.example.com/acme/tool"}; !reflect.DeepEqual(exec.calls[0][:3], want) {
			t.Fatalf("args = %#v, want prefix %#v", exec.calls[0], want)
		}
		if !test.fail {
			err := caps.Require("merge")
			if _, ok := errors.AsType[*MethodNotAllowedError](err); !ok {
				t.Fatalf("Require: %v", err)
			}
		}
	}
}

func TestCheckMergeAllowed(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		queue  string
		method string
		want   string
	}{
		{"false", "squash", ""}, {"false", "merge", "disabled"}, {"true", "squash", "merge-queue"}, {"null", "squash", "queue status"},
	} {
		data := `{"data":{"repository":{"url":"https://git.example.com/acme/tool","mergeCommitAllowed":false,"squashMergeAllowed":true,"rebaseMergeAllowed":true,"pullRequest":{"isMergeQueueEnabled":` + test.queue + `}}}}`
		exec := &stubExecutor{output: []byte(data)}
		err := newClient(exec).CheckMergeAllowed(context.Background(), acmeTool, 42, test.method)
		if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
			t.Fatalf("%+v: %v", test, err)
		}
		args := strings.Join(exec.calls[0], " ")
		if !strings.Contains(args, "--hostname git.example.com") || !strings.Contains(args, "number=42") {
			t.Fatal(args)
		}
	}
}

func TestReadMergeCapabilitiesReportsTheRepositoryGitHubReturns(t *testing.T) {
	t.Parallel()
	exec := &stubExecutor{output: []byte(`{"url":"https://GIT.example.com/Acme/Tool","mergeCommitAllowed":true,"squashMergeAllowed":true,"rebaseMergeAllowed":true}`)}
	caps, err := newClient(exec).ReadMergeCapabilities(context.Background(), repo.Repository{})
	if err != nil || caps.Repo != acmeTool {
		t.Fatalf("ReadMergeCapabilities() = %+v, %v; want repository %s", caps, err, acmeTool)
	}
	if want := []string{"repo", "view", "--json"}; !reflect.DeepEqual(exec.calls[0][:3], want) {
		t.Fatalf("args = %#v, want gh to infer the repository", exec.calls[0])
	}
	for _, url := range []string{"http://git.example.com/acme/tool", "https://git.example.com/acme"} {
		exec := &stubExecutor{output: []byte(`{"url":"` + url + `","mergeCommitAllowed":true,"squashMergeAllowed":true,"rebaseMergeAllowed":true}`)}
		if _, err := newClient(exec).ReadMergeCapabilities(context.Background(), acmeTool); err == nil || !strings.Contains(err.Error(), "invalid repository URL") {
			t.Fatalf("%s: error = %v, want invalid repository URL", url, err)
		}
	}
}

func TestCheckMergeAllowedSendsTheRepositoryHost(t *testing.T) {
	t.Parallel()
	data := `{"data":{"repository":{"url":"https://ghes.example.com/acme/tool","mergeCommitAllowed":true,"squashMergeAllowed":true,"rebaseMergeAllowed":true,"pullRequest":{"isMergeQueueEnabled":false}}}}`
	for _, test := range []struct {
		repository repo.Repository
		host       string
	}{
		{repo.MustParse("acme/tool", repo.DefaultHost), "github.com"},
		{repo.MustParse("acme/tool", "ghes.example.com"), "ghes.example.com"},
	} {
		exec := &stubExecutor{output: []byte(data)}
		if err := newClient(exec).CheckMergeAllowed(context.Background(), test.repository, 42, "merge"); err != nil {
			t.Fatal(err)
		}
		args := exec.calls[0]
		if !containsArgPair(args, "--hostname", test.host) || !containsArgPair(args, "-f", "owner=acme") || !containsArgPair(args, "-f", "name=tool") {
			t.Fatalf("args = %#v, want --hostname %s with owner and name", args, test.host)
		}
	}
}

func TestCheckMergeAllowedNeedsARepository(t *testing.T) {
	t.Parallel()
	exec := &stubExecutor{}
	err := newClient(exec).CheckMergeAllowed(context.Background(), repo.Repository{}, 42, "merge")
	if err == nil || !strings.Contains(err.Error(), "no repository given") || len(exec.calls) != 0 {
		t.Fatalf("error = %v, calls = %v; want no repository error without calling gh", err, exec.calls)
	}
}
