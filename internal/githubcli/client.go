// Package githubcli wraps the GitHub CLI for repository and pull request operations.
package githubcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/JakeTRogers/depflow/v3/internal/merge"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

const maxCommandErrorOutput = 512

// ghExitAuthRequired is the exit status gh uses when authentication is required.
const ghExitAuthRequired = 4

// ErrAuthRequired reports that gh is not authenticated for the target host.
var ErrAuthRequired = errors.New("gh authentication required")

// errNoRepository rejects the zero Repository for gh api requests, which cannot infer one.
var errNoRepository = errors.New("no repository given")

// graphqlEndpoint is the gh api endpoint of GitHub's GraphQL API.
const graphqlEndpoint = "graphql"

// apiArgs returns the leading arguments of a gh api request about repository: the endpoint, then
// the flag that sends the request to repository's host. endpoint is graphqlEndpoint, whose query
// gets repository's owner and name as its $owner and $name variables, or a REST path relative to
// repos/OWNER/REPO. gh api cannot infer a repository, so the zero Repository is errNoRepository.
func apiArgs(repository repo.Repository, endpoint string) ([]string, error) {
	if repository.IsZero() {
		return nil, errNoRepository
	}
	if endpoint == graphqlEndpoint {
		args := append([]string{"api", graphqlEndpoint}, repository.HostnameArgs()...)
		return append(args, "-f", "owner="+repository.Owner(), "-f", "name="+repository.Name()), nil
	}
	return append([]string{"api", "repos/" + repository.Owner() + "/" + repository.Name() + "/" + endpoint}, repository.HostnameArgs()...), nil
}

// commandError reports a failed gh invocation by gh's own message, falling back to the process
// error (such as "exit status 1") when gh printed nothing.
type commandError struct {
	err    error
	output string
}

func (e *commandError) Error() string {
	if e.output != "" {
		return e.output
	}
	return e.err.Error()
}

func (e *commandError) Unwrap() []error {
	var coded interface{ ExitCode() int }
	if errors.As(e.err, &coded) && coded.ExitCode() == ghExitAuthRequired {
		return []error{e.err, ErrAuthRequired}
	}
	return []error{e.err}
}

type executor interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
}

var (
	execCommandContext = exec.CommandContext
	execLookPath       = exec.LookPath
)

type ghExecutor struct {
	path string
}

func newGHExecutor() (ghExecutor, error) {
	path, err := execLookPath("gh")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return ghExecutor{}, fmt.Errorf("gh CLI not found on PATH: %w", err)
		}
		return ghExecutor{}, fmt.Errorf("locating gh CLI: %w", err)
	}

	if !filepath.IsAbs(path) {
		path, err = filepath.Abs(path)
		if err != nil {
			return ghExecutor{}, fmt.Errorf("resolving absolute gh CLI path: %w", err)
		}
	}

	return ghExecutor{path: path}, nil
}

// Run returns only what gh wrote to stdout. gh can also write to stderr when it succeeds, such as
// hints or GH_DEBUG logs, which would corrupt the JSON callers decode. A failure is reported by
// stderr, or by stdout when stderr is empty.
func (g ghExecutor) Run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := execCommandContext(ctx, g.path, args...)
	cmd.Env = append(os.Environ(), "GH_PAGER=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			// A gh the context killed reports only how it exited ("signal: killed"), so name
			// the cancellation or deadline that ended it instead.
			return nil, ctxErr
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("gh CLI not found on PATH: %w", err)
		}

		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = strings.TrimSpace(string(stdout))
		}
		return nil, &commandError{err: err, output: truncateOutput(message, maxCommandErrorOutput)}
	}

	return stdout, nil
}

type client struct {
	exec executor
}

// Client provides the GitHub operations exposed by this package. Each operation targets the
// repository it is given; the zero Repository leaves gh to infer it from the current directory
// where gh can, and is an error where it cannot.
type Client interface {
	ListOpenPullRequests(ctx context.Context, repository repo.Repository, limit int) ([]PullRequest, error)
	FirstCommitMessages(ctx context.Context, repository repo.Repository, numbers []int) (map[int]string, error)
	ViewPullRequest(ctx context.Context, repository repo.Repository, number int) (PRDetail, error)
	ApprovePullRequest(ctx context.Context, repository repo.Repository, number int) error
	MergePullRequest(ctx context.Context, repository repo.Repository, number int, admin bool, method merge.Method, headSHA string) error
	ReadMergeCapabilities(ctx context.Context, repository repo.Repository) (MergeCapabilities, error)
	CheckMergeAllowed(ctx context.Context, repository repo.Repository, number int, method merge.Method) error
	CommentOnPR(ctx context.Context, repository repo.Repository, number int, body string) (int64, error)
	ListCommentReactions(ctx context.Context, repository repo.Repository, commentID int64) ([]Reaction, error)
	ListWorkflowRuns(ctx context.Context, repository repo.Repository, branch string) ([]WorkflowRun, error)
	CompareBranches(ctx context.Context, repository repo.Repository, base string, head string) (BranchComparison, error)
	ResolveRepo(ctx context.Context) (repo.Repository, error)
	ListOpenDependabotAlerts(ctx context.Context, repository repo.Repository) ([]DependabotAlert, error)
}

// NewClient returns a GitHub CLI client backed by the `gh` executable.
func NewClient() (Client, error) {
	exec, err := newGHExecutor()
	if err != nil {
		return nil, err
	}

	return newClient(exec), nil
}

// NewLazyClient defers locating gh until a GitHub operation is requested.
func NewLazyClient() Client {
	return newClient(&lazyExecutor{})
}

type lazyExecutor struct {
	once sync.Once
	exec ghExecutor
	err  error
}

func (lazy *lazyExecutor) Run(ctx context.Context, args ...string) ([]byte, error) {
	lazy.once.Do(func() { lazy.exec, lazy.err = newGHExecutor() })
	if lazy.err != nil {
		return nil, lazy.err
	}
	return lazy.exec.Run(ctx, args...)
}

func newClient(exec executor) *client {
	return &client{exec: exec}
}

// ResolveRepo returns the current GitHub repository inferred by the gh CLI, host included.
func (c *client) ResolveRepo(ctx context.Context) (repo.Repository, error) {
	var response struct {
		URL string `json:"url"`
	}

	if err := c.runJSON(ctx, &response, "repo", "view", "--json", "url"); err != nil {
		return repo.Repository{}, fmt.Errorf("resolving repository: %w", err)
	}

	repository, err := repo.FromURL(response.URL)
	if err != nil {
		return repo.Repository{}, fmt.Errorf("resolving repository: %w", err)
	}
	return repository, nil
}

func truncateOutput(output string, limit int) string {
	if len(output) <= limit {
		return output
	}

	const suffix = "..."
	if limit <= len(suffix) {
		return suffix[:limit]
	}

	return output[:limit-len(suffix)] + suffix
}

func (c *client) runJSON(ctx context.Context, destination any, args ...string) error {
	output, err := c.exec.Run(ctx, args...)
	if err != nil {
		return &OperationError{Operation: "running gh " + commandSummary(args), Err: err}
	}

	if err := json.Unmarshal(output, destination); err != nil {
		return &OperationError{Operation: "decoding gh " + commandSummary(args) + " JSON", Err: err}
	}

	return nil
}

// commandSummary names a gh invocation by its leading non-flag arguments, such as "pr view 42",
// so errors stay readable without repeating every flag and JSON field.
func commandSummary(args []string) string {
	for i, arg := range args {
		if strings.HasPrefix(arg, "-") {
			return strings.Join(args[:i], " ")
		}
	}
	return strings.Join(args, " ")
}
