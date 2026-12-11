// Repository capability checks run before mutating GitHub state.
package githubcli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/JakeTRogers/depflow/v3/internal/merge"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// MergeCapabilities lists repository-wide enabled methods, not branch permissions.
type MergeCapabilities struct {
	Repo    repo.Repository
	Methods []merge.Method
}

// ErrMergeQueueUnsupported marks a known queue policy rather than a lookup failure.
var ErrMergeQueueUnsupported = errors.New("queue-managed merging is not supported by depflow (including --admin)")

// MethodNotAllowedError reports a repository preference conflict.
type MethodNotAllowedError struct {
	Method       merge.Method
	Capabilities MergeCapabilities
}

func (err *MethodNotAllowedError) Error() string {
	allowed := err.Capabilities.MethodList()
	if allowed == "" {
		allowed = "none"
	}
	return fmt.Sprintf("merge method %q is disabled for %s; repository-enabled methods: %s", err.Method, err.Capabilities.Repo, allowed)
}

// MethodList names the enabled merge methods, separated by commas, such as "squash, rebase". It is
// empty when the repository enables none.
func (caps MergeCapabilities) MethodList() string {
	names := make([]string, 0, len(caps.Methods))
	for _, method := range caps.Methods {
		names = append(names, method.String())
	}
	return strings.Join(names, ", ")
}

// Require rejects methods that the repository explicitly disables.
func (caps MergeCapabilities) Require(method merge.Method) error {
	if method.IsZero() {
		return merge.ErrNoMethod
	}
	if !slices.Contains(caps.Methods, method) {
		return &MethodNotAllowedError{Method: method, Capabilities: caps}
	}
	return nil
}

type capabilityResponse struct {
	URL                string `json:"url"`
	MergeCommitAllowed *bool  `json:"mergeCommitAllowed"`
	SquashMergeAllowed *bool  `json:"squashMergeAllowed"`
	RebaseMergeAllowed *bool  `json:"rebaseMergeAllowed"`
}

func (response capabilityResponse) capabilities() (MergeCapabilities, error) {
	repository, err := repo.FromURL(response.URL)
	if err != nil {
		return MergeCapabilities{}, fmt.Errorf("GitHub returned an unexpected repository: %w", err)
	}
	if response.MergeCommitAllowed == nil || response.SquashMergeAllowed == nil || response.RebaseMergeAllowed == nil {
		return MergeCapabilities{}, errors.New("GitHub returned incomplete merge capabilities")
	}
	enabled := map[merge.Method]bool{
		merge.Merge():  *response.MergeCommitAllowed,
		merge.Squash(): *response.SquashMergeAllowed,
		merge.Rebase(): *response.RebaseMergeAllowed,
	}
	caps := MergeCapabilities{Repo: repository}
	for _, method := range merge.Methods() {
		if enabled[method] {
			caps.Methods = append(caps.Methods, method)
		}
	}
	return caps, nil
}

// ReadMergeCapabilities reads which merge methods repository enables; for the zero Repository, gh
// infers the repository and the result names it.
func (c *client) ReadMergeCapabilities(ctx context.Context, repository repo.Repository) (MergeCapabilities, error) {
	args := []string{"repo", "view"}
	if !repository.IsZero() {
		args = append(args, repository.String())
	}
	args = append(args, "--json", "url,mergeCommitAllowed,squashMergeAllowed,rebaseMergeAllowed")
	var response capabilityResponse
	if err := c.runJSON(ctx, &response, args...); err != nil {
		return MergeCapabilities{}, fmt.Errorf("reading repository merge capabilities: %w", err)
	}
	return response.capabilities()
}

// CheckMergeAllowed refreshes repository permissions and rejects queue-managed PRs.
func (c *client) CheckMergeAllowed(ctx context.Context, repository repo.Repository, number int, method merge.Method) error {
	if method.IsZero() {
		return fmt.Errorf("checking merge policy for PR #%d: %w", number, merge.ErrNoMethod)
	}
	args, err := apiArgs(repository, graphqlEndpoint)
	if err != nil {
		return fmt.Errorf("checking merge policy for PR #%d: %w", number, err)
	}
	const query = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){url mergeCommitAllowed squashMergeAllowed rebaseMergeAllowed pullRequest(number:$number){isMergeQueueEnabled}}}`
	var response struct {
		Data struct {
			Repository struct {
				capabilityResponse
				PullRequest struct {
					IsMergeQueueEnabled *bool `json:"isMergeQueueEnabled"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	args = append(args, "-f", "query="+query, "-F", "number="+strconv.Itoa(number))
	if err := c.runJSON(ctx, &response, args...); err != nil {
		return fmt.Errorf("checking merge policy for PR #%d: %w", number, err)
	}
	if len(response.Errors) > 0 {
		return fmt.Errorf("checking merge policy: %s", response.Errors[0].Message)
	}
	caps, err := response.Data.Repository.capabilities()
	if err != nil {
		return err
	}
	queue := response.Data.Repository.PullRequest.IsMergeQueueEnabled
	if queue == nil {
		return fmt.Errorf("GitHub did not return merge queue status for PR #%d", number)
	}
	if *queue {
		return fmt.Errorf("PR #%d targets a merge-queue-enabled branch: %w", number, ErrMergeQueueUnsupported)
	}
	return caps.Require(method)
}
