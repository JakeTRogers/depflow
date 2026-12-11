package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/internal/githubcli"
	"github.com/JakeTRogers/depflow/internal/githubtest"
)

// executeWithHostRecorders runs execute for one patch PR and returns the fake that served every
// GitHub call, which records the repository each one was sent to.
func executeWithHostRecorders(t *testing.T, getenv func(string) string, args ...string) *githubtest.GitHub {
	t.Helper()

	fake := fakeGitHub(&fakeLister{pullRequests: []githubcli.PullRequest{dependabotPullRequest(42, "Bump foo from 1.0.0 to 1.0.1", "dependabot/go_modules/foo-1.0.1", false)}})
	run := runWithDeps(t, commandDeps{lister: fake, operator: fake, getenv: getenv}, "", append(args, "execute")...)
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}
	return fake
}

func TestBareRepoTargetsGHHostForMergePolicyAndAlerts(t *testing.T) {
	t.Setenv("GH_HOST", "ghes.example.com")

	fake := executeWithHostRecorders(t, os.Getenv, "--repo", "acme/tool")

	const want = "ghes.example.com/acme/tool"
	for _, op := range []githubtest.Op{
		githubtest.OpListPRs, githubtest.OpFirstCommits, githubtest.OpListAlerts,
		githubtest.OpCheckMergeAllowed, githubtest.OpReadCapabilities,
		githubtest.OpView, githubtest.OpCompare, githubtest.OpApprove, githubtest.OpMerge,
	} {
		assertAllReposEqual(t, callRepos(fake, op), want)
	}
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

			fake := executeWithHostRecorders(t, test.getenv, "--repo", test.repo)
			for _, op := range []githubtest.Op{githubtest.OpListPRs, githubtest.OpListAlerts, githubtest.OpCheckMergeAllowed, githubtest.OpMerge} {
				assertAllReposEqual(t, callRepos(fake, op), test.want)
			}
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
	lister := &fakeLister{pullRequests: []githubcli.PullRequest{dependabotPullRequest(42, "Bump foo from 1.0.0 to 1.0.1", "dependabot/go_modules/foo-1.0.1", false)}}
	operator := fakeGitHub(lister)
	run := runWithDeps(t, commandDeps{lister: lister, operator: operator, resolver: resolver}, "", "execute")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}
	if lister.repo != "" {
		t.Fatalf("lister repo = %q, want gh to infer it during discovery", lister.repo)
	}
	const want = "ghes.example.com/acme/tool"
	assertAllReposEqual(t, callRepos(operator, githubtest.OpReadCapabilities), want)
	assertAllReposEqual(t, callRepos(operator, githubtest.OpCheckMergeAllowed), want)
	assertAllReposEqual(t, callRepos(operator, githubtest.OpMerge), want)
	if resolver.calls != 1 {
		t.Fatalf("ResolveRepo() calls = %d, want 1", resolver.calls)
	}
}
