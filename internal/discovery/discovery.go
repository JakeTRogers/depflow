// Package discovery finds a repository's open Dependabot PRs and classifies each one in full:
// from its title, body and branch, from the metadata in its first commit, and from the
// repository's open Dependabot alerts.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// Source reads the GitHub data that discovery classifies. The gh client in internal/githubcli
// implements it.
type Source interface {
	// ListOpenPullRequests returns up to limit open PRs of repository. The zero Repository leaves
	// gh to infer the repository from the current directory.
	ListOpenPullRequests(ctx context.Context, repository repo.Repository, limit int) ([]githubcli.PullRequest, error)
	// FirstCommitMessages returns the message of the first commit of each PR in numbers, keyed by
	// number.
	FirstCommitMessages(ctx context.Context, repository repo.Repository, numbers []int) (map[int]string, error)
	// ListOpenDependabotAlerts returns the repository's open Dependabot alerts.
	ListOpenDependabotAlerts(ctx context.Context, repository repo.Repository) ([]githubcli.DependabotAlert, error)
}

// Query says where to discover open Dependabot PRs.
type Query struct {
	// Repository is the repository whose PRs to discover. The zero Repository leaves gh to infer
	// it from the current directory; the follow-up reads then go to the repository named in the
	// PRs' URLs, host included.
	Repository repo.Repository
	// Limit is the most PRs the caller will use. It sizes the first request for open PRs;
	// discovery then asks for more until it has listed every open PR, up to maxPullRequests.
	Limit int
}

const (
	// firstRequest is the fewest open PRs discovery asks for at once.
	firstRequest = 100
	// maxPullRequests caps the open PRs discovery lists.
	maxPullRequests = 1000
)

// Result is what discovery found.
type Result struct {
	// Repository is the repository the PRs were discovered in: Query.Repository, or when that is
	// zero, the repository named in the PRs' URLs. It is zero when neither names one, such as
	// when gh infers a repository that has no open Dependabot PRs.
	Repository repo.Repository
	// PRs are the open Dependabot PRs, classified, in PR-number order.
	PRs []dependabot.PR
	// AlertsErr is why every PR's security status is unknown: the repository's Dependabot alerts
	// could not be read, or ErrUnknownRepository. It is nil when they were read, or when there
	// were no PRs to check.
	AlertsErr error
}

// ErrUnknownRepository reports that the PRs' repository could not be determined, so neither
// their first commits nor the repository's alerts could be read.
var ErrUnknownRepository = errors.New("the pull requests' repository could not be determined")

// Discover lists the open PRs of query's repository and returns the Dependabot PRs among them,
// classified, with the repository it found them in. Only the PR list is required: when the first
// commits cannot be read, the PRs' dependency types stay unknown, and when the alerts cannot be
// read, their security statuses stay unknown and Result.AlertsErr says why. Discover fails when
// the PRs cannot be listed or ctx is done.
func Discover(ctx context.Context, source Source, query Query) (Result, error) {
	pullRequests, err := listOpenPullRequests(ctx, source, query)
	if err != nil {
		return Result{}, fmt.Errorf("discovering open pull requests: %w", err)
	}

	raws := make([]dependabot.RawPR, 0, len(pullRequests))
	for _, pullRequest := range pullRequests {
		if dependabot.IsAuthor(pullRequest.Author.Login) {
			raws = append(raws, rawPR(pullRequest))
		}
	}
	if len(raws) == 0 {
		return Result{Repository: query.Repository}, nil
	}

	// gh infers a repository only for the PR list; the follow-up reads need it named.
	repository := query.Repository
	if repository.IsZero() {
		if fromURL, err := repo.FromPullRequestURL(raws[0].URL); err == nil {
			repository = fromURL
		}
	}

	if err := readFirstCommits(ctx, source, repository, raws); err != nil {
		return Result{}, err
	}

	prs := make([]dependabot.PR, 0, len(raws))
	for _, raw := range raws {
		if pr, ok := dependabot.Normalize(raw); ok {
			prs = append(prs, pr)
		}
	}
	sort.Slice(prs, func(i, j int) bool { return prs[i].Number < prs[j].Number })

	alertsErr, err := markSecurityUpdates(ctx, source, repository, prs)
	if err != nil {
		return Result{}, err
	}
	return Result{Repository: repository, PRs: prs, AlertsErr: alertsErr}, nil
}

// listOpenPullRequests lists the open PRs, asking for twice as many each time a response is full,
// until a response holds them all or maxPullRequests is reached.
func listOpenPullRequests(ctx context.Context, source Source, query Query) ([]githubcli.PullRequest, error) {
	request := min(max(query.Limit, firstRequest), maxPullRequests)
	for {
		pullRequests, err := source.ListOpenPullRequests(ctx, query.Repository, request)
		if err != nil {
			return nil, err
		}
		if len(pullRequests) < request || request == maxPullRequests {
			return pullRequests, nil
		}
		request = min(request*2, maxPullRequests)
	}
}

// readFirstCommits records each PR's first commit message, where Dependabot reports the
// dependency type. A read that fails leaves the messages empty; only a cancelled read is an
// error.
func readFirstCommits(ctx context.Context, source Source, repository repo.Repository, raws []dependabot.RawPR) error {
	if repository.IsZero() {
		return nil
	}

	numbers := make([]int, 0, len(raws))
	for _, raw := range raws {
		numbers = append(numbers, raw.Number)
	}
	messages, err := source.FirstCommitMessages(ctx, repository, numbers)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("reading Dependabot commit metadata: %w", ctxErr)
		}
		return nil
	}
	for index := range raws {
		raws[index].FirstCommitMessage = messages[raws[index].Number]
	}
	return nil
}

// markSecurityUpdates records which PRs update a package with an open Dependabot alert. When the
// alerts cannot be read it returns why as alertsErr and leaves every status unknown; only a
// cancelled read is an error.
func markSecurityUpdates(ctx context.Context, source Source, repository repo.Repository, prs []dependabot.PR) (alertsErr, err error) {
	if repository.IsZero() {
		return ErrUnknownRepository, nil
	}

	alerts, err := source.ListOpenDependabotAlerts(ctx, repository)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("reading Dependabot alerts: %w", ctxErr)
		}
		return err, nil
	}
	dependabot.MarkSecurityUpdates(prs, domainAlerts(alerts))
	return nil, nil
}

// rawPR maps a PR as gh lists it to the domain's input for classification.
func rawPR(pullRequest githubcli.PullRequest) dependabot.RawPR {
	labels := make([]string, 0, len(pullRequest.Labels))
	for _, label := range pullRequest.Labels {
		labels = append(labels, label.Name)
	}
	return dependabot.RawPR{
		Number:  pullRequest.Number,
		Title:   pullRequest.Title,
		Body:    pullRequest.Body,
		URL:     pullRequest.URL,
		Author:  pullRequest.Author.Login,
		BaseRef: pullRequest.BaseRefName,
		HeadRef: pullRequest.HeadRefName,
		Labels:  labels,
		Draft:   pullRequest.IsDraft,
	}
}

// domainAlerts maps alerts as gh reports them to the domain's alerts.
func domainAlerts(alerts []githubcli.DependabotAlert) []dependabot.Alert {
	mapped := make([]dependabot.Alert, 0, len(alerts))
	for _, alert := range alerts {
		mapped = append(mapped, dependabot.Alert{Ecosystem: alert.Ecosystem, Package: alert.Package, Severity: alert.Severity})
	}
	return mapped
}
