package githubcli

import (
	"context"
	"fmt"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// WorkflowRun represents a GitHub Actions workflow run.
type WorkflowRun struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HeadSHA    string `json:"headSha"`
	Event      string `json:"event"`
	StartedAt  string `json:"startedAt"`
}

// ListWorkflowRuns returns recent workflow runs for a branch.
func (c *client) ListWorkflowRuns(ctx context.Context, repository repo.Repository, branch string) ([]WorkflowRun, error) {
	args := []string{
		"run",
		"list",
		"--branch",
		branch,
		"--json",
		"name,status,conclusion,headSha,event,startedAt",
	}
	args = append(args, repository.RepoArgs()...)

	var runs []WorkflowRun
	if err := c.runJSON(ctx, &runs, args...); err != nil {
		return nil, fmt.Errorf("listing workflow runs for branch %s: %w", branch, err)
	}

	return runs, nil
}
