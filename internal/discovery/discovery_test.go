package discovery_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"testing/synctest"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
	"github.com/JakeTRogers/depflow/v3/internal/discovery"
	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// Commit messages below are first commits of real Dependabot PRs, trimmed of release-note links.
// Fixtures marked "derived" splice real entries together for cases no real PR showed.
const (
	// JakeTRogers/depflow#38 (go_modules).
	productionCommitMessage = `fix(deps): bump github.com/spf13/pflag from 1.0.10 to 1.1.0

Bumps [github.com/spf13/pflag](https://github.com/spf13/pflag) from 1.0.10 to 1.1.0.

---
updated-dependencies:
- dependency-name: github.com/spf13/pflag
  dependency-version: 1.1.0
  dependency-type: direct:production
  update-type: version-update:semver-minor
...

Signed-off-by: dependabot[bot] <support@github.com>`

	// JakeTRogers/timeBuddy#64 (go_modules).
	indirectCommitMessage = `fix(deps): bump github.com/go-viper/mapstructure/v2 from 2.3.0 to 2.4.0

---
updated-dependencies:
- dependency-name: github.com/go-viper/mapstructure/v2
  dependency-version: 2.4.0
  dependency-type: indirect
...

Signed-off-by: dependabot[bot] <support@github.com>`

	// JakeTRogers/testDependabot#49 (uv).
	groupedDevelopmentCommitMessage = `build(deps-dev): bump the ci group across 1 directory with 2 updates

Bumps the ci group with 2 updates in the / directory: [pytest](https://github.com/pytest-dev/pytest) and [ruff](https://github.com/astral-sh/ruff).

---
updated-dependencies:
- dependency-name: pytest
  dependency-version: 9.0.3
  dependency-type: direct:development
  update-type: version-update:semver-patch
  dependency-group: ci
- dependency-name: ruff
  dependency-version: 0.15.9
  dependency-type: direct:development
  update-type: version-update:semver-patch
  dependency-group: ci
...

Signed-off-by: dependabot[bot] <support@github.com>`

	// Derived from JakeTRogers/testDependabot#2 and #49: a production and a development entry.
	groupedMixedCommitMessage = `build(deps): bump the packages group with 2 updates

---
updated-dependencies:
- dependency-name: httpx
  dependency-version: 0.28.1
  dependency-type: direct:production
  update-type: version-update:semver-minor
  dependency-group: packages
- dependency-name: pytest
  dependency-version: 9.0.3
  dependency-type: direct:development
  update-type: version-update:semver-patch
  dependency-group: packages
...

Signed-off-by: dependabot[bot] <support@github.com>`

	malformedCommitMessage = "Bump lodash\n\n---\nupdated-dependencies:\n- dependency-name: [lodash\n  dependency-type: direct:development\n...\n"
)

var ownerRepo = repo.MustParse("owner/repo", repo.DefaultHost)

// dependabotPR is an open PR of github.com/owner/repo that Dependabot opened.
func dependabotPR(number int, title, headRef string) githubtest.PR {
	return githubtest.PR{
		Number:      number,
		Title:       title,
		URL:         fmt.Sprintf("https://github.com/owner/repo/pull/%d", number),
		Labels:      []string{"dependencies"},
		HeadRefName: headRef,
	}
}

// fakeGitHub returns an in-memory GitHub holding prs.
func fakeGitHub(prs ...githubtest.PR) *githubtest.GitHub {
	fake := githubtest.New()
	for _, pr := range prs {
		fake.AddPR(pr)
	}
	return fake
}

// callRepos lists the repository of each call fake received for op.
func callRepos(fake *githubtest.GitHub, op githubtest.Op) []string {
	var repos []string
	for _, call := range fake.Calls(op) {
		repos = append(repos, call.Repo.String())
	}
	return repos
}

// requestedNumbers lists the PR numbers of each first-commit read fake received.
func requestedNumbers(fake *githubtest.GitHub) [][]int {
	var numbers [][]int
	for _, call := range fake.Calls(githubtest.OpFirstCommits) {
		numbers = append(numbers, call.Numbers)
	}
	return numbers
}

func TestDiscoverClassifiesASingleDependencyFromItsFirstCommit(t *testing.T) {
	t.Parallel()

	pr := dependabotPR(38, "fix(deps): bump github.com/spf13/pflag from 1.0.10 to 1.1.0", "dependabot/go_modules/github.com/spf13/pflag-1.1.0")
	pr.Draft = true
	pr.FirstCommitMessage = productionCommitMessage
	fake := fakeGitHub(pr)

	result, err := discovery.Discover(t.Context(), fake, discovery.Query{Repository: ownerRepo})
	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	if len(result.PRs) != 1 {
		t.Fatalf("Discover() found %d PRs, want 1", len(result.PRs))
	}
	got := result.PRs[0]
	classification := got.Classification
	got.Classification = dependabot.Classification{}
	want := dependabot.PR{
		Number:  38,
		Title:   "fix(deps): bump github.com/spf13/pflag from 1.0.10 to 1.1.0",
		URL:     "https://github.com/owner/repo/pull/38",
		Author:  "app/dependabot",
		BaseRef: "main",
		HeadRef: "dependabot/go_modules/github.com/spf13/pflag-1.1.0",
		Labels:  []string{"dependencies"},
		Draft:   true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PR = %+v, want %+v", got, want)
	}
	if classification.DependencyType != dependabot.DependencyProduction {
		t.Fatalf("DependencyType = %q, want %q", classification.DependencyType, dependabot.DependencyProduction)
	}
	if classification.Ecosystem != "go-modules" || classification.ChangeKind != dependabot.ChangeMinor || classification.Grouped {
		t.Fatalf("Classification = %+v, want an ungrouped go-modules minor update", classification)
	}
	if want := [][]int{{38}}; !reflect.DeepEqual(requestedNumbers(fake), want) {
		t.Fatalf("first commit requests = %v, want %v", requestedNumbers(fake), want)
	}
}

func TestDiscoverReadsTheDependencyTypeFromEachFirstCommit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		title         string
		headRef       string
		commitMessage string
		wantType      dependabot.DependencyType
		wantGrouped   bool
		wantTooling   bool
	}{
		{
			name:          "single dependency",
			title:         "fix(deps): bump github.com/spf13/pflag from 1.0.10 to 1.1.0",
			headRef:       "dependabot/go_modules/github.com/spf13/pflag-1.1.0",
			commitMessage: productionCommitMessage,
			wantType:      dependabot.DependencyProduction,
		},
		{
			name:          "grouped all development",
			title:         "build(deps-dev): bump the ci group across 1 directory with 2 updates",
			headRef:       "dependabot/uv/ci-a3a23d4dd4",
			commitMessage: groupedDevelopmentCommitMessage,
			wantType:      dependabot.DependencyDevelopment,
			wantGrouped:   true,
			wantTooling:   true,
		},
		{
			name:          "grouped mixed production and development",
			title:         "build(deps): bump the packages group with 2 updates",
			headRef:       "dependabot/uv/packages-a599cde353",
			commitMessage: groupedMixedCommitMessage,
			wantType:      dependabot.DependencyProduction,
			wantGrouped:   true,
		},
		{
			name:          "indirect",
			title:         "fix(deps): bump github.com/go-viper/mapstructure/v2 from 2.3.0 to 2.4.0",
			headRef:       "dependabot/go_modules/github.com/go-viper/mapstructure/v2-2.4.0",
			commitMessage: indirectCommitMessage,
			wantType:      dependabot.DependencyIndirect,
		},
		{
			name:     "missing metadata",
			title:    "Bump lodash from 4.17.20 to 4.17.21",
			headRef:  "dependabot/npm_and_yarn/lodash-4.17.21",
			wantType: dependabot.DependencyUnknown,
		},
		{
			name:          "malformed metadata",
			title:         "Bump lodash from 4.17.20 to 4.17.21",
			headRef:       "dependabot/npm_and_yarn/lodash-4.17.21",
			commitMessage: malformedCommitMessage,
			wantType:      dependabot.DependencyUnknown,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			pr := dependabotPR(7, test.title, test.headRef)
			pr.FirstCommitMessage = test.commitMessage

			result, err := discovery.Discover(t.Context(), fakeGitHub(pr), discovery.Query{Repository: ownerRepo})
			if err != nil {
				t.Fatalf("Discover() error = %v", err)
			}
			if len(result.PRs) != 1 {
				t.Fatalf("Discover() found %d PRs, want 1", len(result.PRs))
			}
			got := result.PRs[0].Classification
			if got.DependencyType != test.wantType || got.Grouped != test.wantGrouped || got.DeveloperTooling != test.wantTooling {
				t.Fatalf("DependencyType, Grouped, DeveloperTooling = %q, %t, %t; want %q, %t, %t",
					got.DependencyType, got.Grouped, got.DeveloperTooling, test.wantType, test.wantGrouped, test.wantTooling)
			}
		})
	}
}

func TestDiscoverKeepsOnlyDependabotPRsInNumberOrder(t *testing.T) {
	t.Parallel()

	feature := githubtest.PR{Number: 40, Title: "Feature work", Author: "octocat", HeadRefName: "feature/work"}
	tests := []struct {
		name            string
		prs             []githubtest.PR
		wantNumbers     []int
		wantCommitCalls [][]int
	}{
		{
			name: "non-Dependabot PRs are dropped before their commits are read",
			prs: []githubtest.PR{
				dependabotPR(12, "Bump axios from 1.6.0 to 1.6.1", "dependabot/npm_and_yarn/axios-1.6.1"),
				feature,
				dependabotPR(31, "Bump lodash from 4.17.20 to 4.17.21", "dependabot/npm_and_yarn/lodash-4.17.21"),
			},
			wantNumbers: []int{12, 31},
			// GitHub lists the newest PR first.
			wantCommitCalls: [][]int{{31, 12}},
		},
		{
			name: "no Dependabot PRs reads nothing more",
			prs:  []githubtest.PR{feature},
		},
		{
			name: "no open PRs reads nothing more",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			fake := fakeGitHub(test.prs...)
			result, err := discovery.Discover(t.Context(), fake, discovery.Query{Repository: ownerRepo})
			if err != nil {
				t.Fatalf("Discover() error = %v", err)
			}
			var numbers []int
			for _, pr := range result.PRs {
				numbers = append(numbers, pr.Number)
			}
			if !reflect.DeepEqual(numbers, test.wantNumbers) {
				t.Fatalf("PR numbers = %v, want %v", numbers, test.wantNumbers)
			}
			if !reflect.DeepEqual(requestedNumbers(fake), test.wantCommitCalls) {
				t.Fatalf("first commit requests = %v, want %v", requestedNumbers(fake), test.wantCommitCalls)
			}
			if alertReads := fake.Calls(githubtest.OpListAlerts); len(test.wantNumbers) == 0 && len(alertReads) != 0 {
				t.Fatalf("alert reads = %v, want none without Dependabot PRs", alertReads)
			}
		})
	}
}

func TestDiscoverLeavesTheDependencyTypeUnknownWhenFirstCommitsCannotBeRead(t *testing.T) {
	t.Parallel()

	pr := dependabotPR(21, "build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group", "dependabot/uv/ci-afcc854bc3")
	pr.FirstCommitMessage = groupedDevelopmentCommitMessage
	fake := fakeGitHub(pr)
	fake.Fail(githubtest.OpFirstCommits, 0, errors.New("GraphQL: boom"))

	result, err := discovery.Discover(t.Context(), fake, discovery.Query{Repository: ownerRepo})
	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	if len(result.PRs) != 1 {
		t.Fatalf("Discover() found %d PRs, want 1", len(result.PRs))
	}
	got := result.PRs[0].Classification
	if got.DependencyType != dependabot.DependencyUnknown {
		t.Fatalf("DependencyType = %q, want %q", got.DependencyType, dependabot.DependencyUnknown)
	}
	// The ruff keyword still marks the PR as developer tooling without its dependency type.
	if !got.DeveloperTooling {
		t.Fatal("DeveloperTooling = false, want true from the keyword hint")
	}
}

func TestDiscoverStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	for _, op := range []githubtest.Op{githubtest.OpFirstCommits, githubtest.OpListAlerts} {
		t.Run(string(op), func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				fake := fakeGitHub(dependabotPR(7, "Bump lodash from 4.17.20 to 4.17.21", "dependabot/npm_and_yarn/lodash-4.17.21"))
				fake.Hang(op)
				// Cancel once discovery is waiting on op.
				go func() {
					synctest.Wait()
					cancel()
				}()

				result, err := discovery.Discover(ctx, fake, discovery.Query{Repository: ownerRepo})
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("Discover() error = %v, want context.Canceled", err)
				}
				if len(result.PRs) != 0 {
					t.Fatalf("Discover() returned %d PRs after cancellation, want none", len(result.PRs))
				}
				if calls := fake.Calls(); calls[len(calls)-1].Op != op || len(fake.Calls(op)) != 1 {
					t.Fatalf("calls = %v, want discovery to stop at the one cancelled %s call", calls, op)
				}
			})
		})
	}
}

func TestDiscoverMarksSecurityUpdatesFromOpenAlerts(t *testing.T) {
	t.Parallel()

	readErr := errors.New("HTTP 403: Resource not accessible by integration")
	tests := []struct {
		name         string
		alerts       []githubcli.DependabotAlert
		alertsErr    error
		want         map[int]dependabot.SecurityStatus
		wantAlertErr error
	}{
		{
			name: "an alert for a PR's package marks it with the alert's severity",
			alerts: []githubcli.DependabotAlert{
				{Ecosystem: "npm", Package: "axios", Severity: "medium"},
				{Ecosystem: "npm", Package: "axios", Severity: "HIGH"},
				{Ecosystem: "pip", Package: "lodash", Severity: "critical"},
			},
			want: map[int]dependabot.SecurityStatus{
				10: {Checked: true},
				11: {Checked: true, Update: true, Severity: "high"},
			},
		},
		{
			name:         "a failed read leaves every status unknown and says why",
			alertsErr:    readErr,
			want:         map[int]dependabot.SecurityStatus{10: {}, 11: {}},
			wantAlertErr: readErr,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			fake := fakeGitHub(
				dependabotPR(10, "Bump lodash from 4.17.20 to 4.17.21", "dependabot/npm_and_yarn/lodash-4.17.21"),
				dependabotPR(11, "Bump axios from 1.6.0 to 1.7.0", "dependabot/npm_and_yarn/axios-1.7.0"),
			)
			for _, alert := range test.alerts {
				fake.AddAlert(alert)
			}
			fake.Fail(githubtest.OpListAlerts, 0, test.alertsErr)

			result, err := discovery.Discover(t.Context(), fake, discovery.Query{Repository: ownerRepo})
			if err != nil {
				t.Fatalf("Discover() error = %v", err)
			}
			got := make(map[int]dependabot.SecurityStatus, len(result.PRs))
			for _, pr := range result.PRs {
				got[pr.Number] = pr.Classification.Security
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("security statuses = %+v, want %+v", got, test.want)
			}
			if test.wantAlertErr == nil && result.AlertsErr != nil {
				t.Fatalf("AlertsErr = %v, want nil", result.AlertsErr)
			}
			if test.wantAlertErr != nil && !errors.Is(result.AlertsErr, test.wantAlertErr) {
				t.Fatalf("AlertsErr = %v, want %v", result.AlertsErr, test.wantAlertErr)
			}
			if want := []string{"github.com/owner/repo"}; !reflect.DeepEqual(callRepos(fake, githubtest.OpListAlerts), want) {
				t.Fatalf("alert reads = %v, want %v", callRepos(fake, githubtest.OpListAlerts), want)
			}
		})
	}
}

func TestDiscoverSendsFollowUpReadsToThePullRequestsRepository(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		repository   repo.Repository
		url          string
		wantRepos    []string
		wantAlertErr error
	}{
		{
			name:      "an inferred repository is read from the PR URL, host included",
			url:       "https://ghe.example.com/Owner/Repo/pull/21",
			wantRepos: []string{"ghe.example.com/owner/repo"},
		},
		{
			name:       "a given repository is kept",
			repository: ownerRepo,
			url:        "https://ghe.example.com/owner/repo/pull/21",
			wantRepos:  []string{"github.com/owner/repo"},
		},
		{
			name:         "an unreadable PR URL leaves the repository unknown",
			url:          "https://ghe.example.com/owner/repo",
			wantAlertErr: discovery.ErrUnknownRepository,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			pr := dependabotPR(21, "Bump lodash from 4.17.20 to 4.17.21", "dependabot/npm_and_yarn/lodash-4.17.21")
			pr.URL = test.url
			fake := fakeGitHub(pr)

			result, err := discovery.Discover(t.Context(), fake, discovery.Query{Repository: test.repository})
			if err != nil {
				t.Fatalf("Discover() error = %v", err)
			}
			if want := []string{test.repository.String()}; !reflect.DeepEqual(callRepos(fake, githubtest.OpListPRs), want) {
				t.Fatalf("list reads = %v, want %v", callRepos(fake, githubtest.OpListPRs), want)
			}
			if got := callRepos(fake, githubtest.OpFirstCommits); !reflect.DeepEqual(got, test.wantRepos) {
				t.Fatalf("first commit reads = %v, want %v", got, test.wantRepos)
			}
			if got := callRepos(fake, githubtest.OpListAlerts); !reflect.DeepEqual(got, test.wantRepos) {
				t.Fatalf("alert reads = %v, want %v", got, test.wantRepos)
			}
			if !errors.Is(result.AlertsErr, test.wantAlertErr) {
				t.Fatalf("AlertsErr = %v, want %v", result.AlertsErr, test.wantAlertErr)
			}
			if len(result.PRs) != 1 {
				t.Fatalf("Discover() found %d PRs, want 1", len(result.PRs))
			}
		})
	}
}

func TestDiscoverReturnsTheRepositoryItUsed(t *testing.T) {
	t.Parallel()

	withURL := func(url string) []githubtest.PR {
		pr := dependabotPR(21, "Bump lodash from 4.17.20 to 4.17.21", "dependabot/npm_and_yarn/lodash-4.17.21")
		pr.URL = url
		return []githubtest.PR{pr}
	}
	tests := []struct {
		name       string
		repository repo.Repository
		prs        []githubtest.PR
		want       string
	}{
		{name: "a given repository", repository: ownerRepo, prs: withURL("https://ghe.example.com/owner/repo/pull/21"), want: "github.com/owner/repo"},
		{name: "a given repository without Dependabot PRs", repository: ownerRepo, want: "github.com/owner/repo"},
		{name: "an inferred repository, from the PR URLs", prs: withURL("https://ghe.example.com/Owner/Repo/pull/21"), want: "ghe.example.com/owner/repo"},
		{name: "an inferred repository without Dependabot PRs is unknown", want: ""},
		{name: "an inferred repository with an unreadable PR URL is unknown", prs: withURL("https://ghe.example.com/owner/repo"), want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			result, err := discovery.Discover(t.Context(), fakeGitHub(test.prs...), discovery.Query{Repository: test.repository})
			if err != nil {
				t.Fatalf("Discover() error = %v", err)
			}
			if got := result.Repository.String(); got != test.want {
				t.Fatalf("Repository = %q, want %q", got, test.want)
			}
		})
	}
}

func TestDiscoverFailsWhenThePullRequestsCannotBeListed(t *testing.T) {
	t.Parallel()

	listErr := errors.New("gh: could not determine the current repository")
	fake := fakeGitHub(dependabotPR(7, "Bump lodash from 4.17.20 to 4.17.21", "dependabot/npm_and_yarn/lodash-4.17.21"))
	fake.Fail(githubtest.OpListPRs, 0, listErr)

	_, err := discovery.Discover(t.Context(), fake, discovery.Query{})
	if !errors.Is(err, listErr) {
		t.Fatalf("Discover() error = %v, want %v", err, listErr)
	}
	if calls := fake.Calls(githubtest.OpFirstCommits, githubtest.OpListAlerts); len(calls) != 0 {
		t.Fatalf("calls after a failed list = %v, want none", calls)
	}
}

func TestDiscoverListsEveryOpenPullRequestUpToTheCap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		open       int
		limit      int
		wantLimits []int
		wantFound  int
	}{
		{name: "fewer open PRs than the first request", open: 3, limit: 1, wantLimits: []int{100}, wantFound: 3},
		{name: "an unset limit asks for the default first", open: 3, wantLimits: []int{100}, wantFound: 3},
		{name: "a larger limit sizes the first request", open: 3, limit: 250, wantLimits: []int{250}, wantFound: 3},
		{name: "the request doubles until every open PR is listed", open: 250, limit: 1, wantLimits: []int{100, 200, 400}, wantFound: 250},
		{name: "growth stops at the cap", open: 2000, limit: 1, wantLimits: []int{100, 200, 400, 800, 1000}, wantFound: 1000},
		{name: "a limit above the cap asks for the cap", open: 2000, limit: 5000, wantLimits: []int{1000}, wantFound: 1000},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			fake := githubtest.New()
			for number := 1; number <= test.open; number++ {
				fake.AddPR(dependabotPR(number, "Bump lodash from 4.17.20 to 4.17.21", "dependabot/npm_and_yarn/lodash-4.17.21"))
			}

			result, err := discovery.Discover(t.Context(), fake, discovery.Query{Repository: ownerRepo, Limit: test.limit})
			if err != nil {
				t.Fatalf("Discover() error = %v", err)
			}
			var limits []int
			for _, call := range fake.Calls(githubtest.OpListPRs) {
				limits = append(limits, call.Limit)
			}
			if !reflect.DeepEqual(limits, test.wantLimits) {
				t.Fatalf("list requests = %v, want %v", limits, test.wantLimits)
			}
			if len(result.PRs) != test.wantFound {
				t.Fatalf("Discover() found %d PRs, want %d", len(result.PRs), test.wantFound)
			}
		})
	}
}
