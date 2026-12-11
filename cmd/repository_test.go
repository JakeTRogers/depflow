package cmd

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/internal/githubcli"
	"github.com/JakeTRogers/depflow/internal/repo"
)

// hostRecordingOperator records the repository of every merge-policy check.
type hostRecordingOperator struct {
	fakeExecuteOperator
	checkedRepos []string
	capsRepos    []string
}

func (operator *hostRecordingOperator) CheckMergeAllowed(_ context.Context, repository repo.Repository, _ int, _ string) error {
	operator.checkedRepos = append(operator.checkedRepos, repository.String())
	return nil
}

func (operator *hostRecordingOperator) ReadMergeCapabilities(ctx context.Context, repository repo.Repository) (githubcli.MergeCapabilities, error) {
	operator.capsRepos = append(operator.capsRepos, repository.String())
	return operator.fakeExecuteOperator.ReadMergeCapabilities(ctx, repository)
}

// executeWithHostRecorders runs execute for one patch PR and returns the fakes, which record the
// repository each GitHub call was sent to.
func executeWithHostRecorders(t *testing.T, getenv func(string) string, args ...string) (*fakeLister, *fakeAlerts, *hostRecordingOperator) {
	t.Helper()

	lister := &fakeLister{pullRequests: []githubcli.PullRequest{dependabotPullRequest(42, "Bump foo from 1.0.0 to 1.0.1", "dependabot/go_modules/foo-1.0.1", false)}}
	alerts := &fakeAlerts{}
	operator := &hostRecordingOperator{}
	run := runWithDeps(t, commandDeps{lister: lister, alerts: alerts, operator: operator, getenv: getenv}, "", append(args, "execute")...)
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}
	return lister, alerts, operator
}

func TestBareRepoTargetsGHHostForMergePolicyAndAlerts(t *testing.T) {
	t.Setenv("GH_HOST", "ghes.example.com")

	lister, alerts, operator := executeWithHostRecorders(t, os.Getenv, "--repo", "acme/tool")

	const want = "ghes.example.com/acme/tool"
	assertAllReposEqual(t, operator.checkedRepos, want)
	assertAllReposEqual(t, alerts.repos, want)
	assertAllReposEqual(t, []string{lister.repo}, want)
	assertAllReposEqual(t, lister.commitRepos, want)
	assertAllReposEqual(t, operator.capsRepos, want)
	assertAllReposEqual(t, operator.viewedRepos, want)
	assertAllReposEqual(t, operator.comparedRepos, want)
	assertAllReposEqual(t, operator.approvedRepos, want)
	assertAllReposEqual(t, operator.mergedRepos, want)
}

func TestRepoFlagHost(t *testing.T) {
	t.Parallel()

	ghHost := func(host string) func(string) string {
		return func(name string) string {
			if name == "GH_HOST" {
				return host
			}
			return ""
		}
	}
	tests := []struct {
		name   string
		repo   string
		getenv func(string) string
		want   string
	}{
		{name: "bare form without GH_HOST uses github.com", repo: "acme/tool", want: "github.com/acme/tool"},
		{name: "bare form with empty GH_HOST uses github.com", repo: "acme/tool", getenv: ghHost(" "), want: "github.com/acme/tool"},
		{name: "bare form uses GH_HOST", repo: "Acme/Tool", getenv: ghHost("ghes.example.com"), want: "ghes.example.com/acme/tool"},
		{name: "host-qualified form ignores GH_HOST", repo: "git.example.com/acme/tool", getenv: ghHost("ghes.example.com"), want: "git.example.com/acme/tool"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			lister, alerts, operator := executeWithHostRecorders(t, test.getenv, "--repo", test.repo)
			assertAllReposEqual(t, operator.checkedRepos, test.want)
			assertAllReposEqual(t, alerts.repos, test.want)
			assertAllReposEqual(t, []string{lister.repo}, test.want)
			assertAllReposEqual(t, operator.mergedRepos, test.want)
		})
	}
}

func TestInvalidRepoFlagFailsBeforeDiscovery(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"--repo", "a/b/c/d", "scan"},
		{"--repo", "acme/..", "plan"},
		{"--repo", "acme", "execute", "--dry-run"},
	} {
		lister := &fakeLister{}
		run := runWithDeps(t, commandDeps{lister: lister}, "", args...)
		if run.err == nil || !strings.Contains(run.err.Error(), "--repo: invalid repository") {
			t.Fatalf("%v: error = %v, want invalid --repo error", args, run.err)
		}
		if len(lister.limits) != 0 {
			t.Fatalf("%v: discovery ran with an invalid --repo", args)
		}
	}
}

func TestResolvedRepositoryIsUsedWithoutRewriting(t *testing.T) {
	t.Parallel()

	// gh reports the repository with the host it inferred; every later call keeps that host.
	resolver := &fakeRepoResolver{repo: "ghes.example.com/acme/tool"}
	operator := &hostRecordingOperator{}
	lister := &fakeLister{pullRequests: []githubcli.PullRequest{dependabotPullRequest(42, "Bump foo from 1.0.0 to 1.0.1", "dependabot/go_modules/foo-1.0.1", false)}}
	run := runWithDeps(t, commandDeps{lister: lister, operator: operator, resolver: resolver}, "", "execute")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}
	if lister.repo != "" {
		t.Fatalf("lister repo = %q, want gh to infer it during discovery", lister.repo)
	}
	const want = "ghes.example.com/acme/tool"
	assertAllReposEqual(t, operator.capsRepos, want)
	assertAllReposEqual(t, operator.checkedRepos, want)
	assertAllReposEqual(t, operator.mergedRepos, want)
	if resolver.calls != 1 {
		t.Fatalf("ResolveRepo() calls = %d, want 1", resolver.calls)
	}
}
