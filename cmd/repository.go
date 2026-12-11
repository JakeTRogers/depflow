// A command resolves its target repository once and passes that value to every later call.

package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/JakeTRogers/depflow/internal/githubcli"
	"github.com/JakeTRogers/depflow/internal/repo"
)

// defaultHost is the host of a bare OWNER/REPO: GH_HOST when set, else github.com.
func defaultHost(deps commandDeps) string {
	if deps.getenv != nil {
		if host := strings.TrimSpace(deps.getenv("GH_HOST")); host != "" {
			return host
		}
	}
	return repo.DefaultHost
}

// targetRepository returns the repository --repo names, or the zero Repository when --repo is
// omitted and gh infers it.
func targetRepository(deps commandDeps, opts *commandOptions) (repo.Repository, error) {
	if strings.TrimSpace(opts.repo) == "" {
		return repo.Repository{}, nil
	}
	repository, err := repo.Parse(opts.repo, defaultHost(deps))
	if err != nil {
		return repo.Repository{}, fmt.Errorf("--repo: %w", err)
	}
	return repository, nil
}

// resolveRepository returns target, or when target is zero, asks gh for the current repository.
func resolveRepository(ctx context.Context, deps commandDeps, target repo.Repository) (repo.Repository, error) {
	if !target.IsZero() {
		return target, nil
	}

	if deps.resolver == nil {
		return repo.Repository{}, errors.New("resolving current repository: no repository resolver configured; " + rerunWithRepoHint(""))
	}

	repository, err := deps.resolver.ResolveRepo(ctx)
	if ctxErr := ctx.Err(); err != nil && ctxErr != nil {
		// A gh killed by the cancellation reports only how it exited, and --repo cannot help a
		// cancelled run.
		return repo.Repository{}, fmt.Errorf("resolving current repository: %w", ctxErr)
	}
	if errors.Is(err, githubcli.ErrAuthRequired) {
		// --repo cannot help when gh is not logged in; gh's own message says how to log in.
		return repo.Repository{}, fmt.Errorf("resolving current repository: %w", err)
	}
	if err != nil {
		return repo.Repository{}, fmt.Errorf("resolving current repository: %w; %s", err, rerunWithRepoHint(""))
	}
	if repository.IsZero() {
		return repo.Repository{}, errors.New("resolving current repository: gh did not return a repository; " + rerunWithRepoHint(""))
	}

	return repository, nil
}
