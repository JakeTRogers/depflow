// Merge preference resolution is shared by normal, edited, and saved plans.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/config"
	"github.com/JakeTRogers/depflow/v3/internal/executor"
	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/merge"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
	"github.com/JakeTRogers/depflow/v3/internal/status"
	"github.com/spf13/cobra"
)

func mergeMethodCompletions(deps commandDeps, opts *commandOptions) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		methods := merge.Methods()
		if target, err := targetRepository(deps, opts); err == nil && deps.operator != nil {
			ctx, cancel := context.WithTimeout(cmd.Context(), 500*time.Millisecond)
			defer cancel()
			if caps, err := deps.operator.ReadMergeCapabilities(ctx, target); err == nil {
				methods = caps.Methods
			}
		}
		return mergeMethodCandidates(methods), cobra.ShellCompDirectiveNoFileComp
	}
}

// prepareMerge chooses the merge method, runs the merge preflight, and prints what a run starts
// with: which method it merges with, where, and with -v what that came from. A zero target is first
// resolved through gh; the returned Repository is the one the run uses from then on. A dry run
// reports checks it cannot complete as warnings, and skips the preflight when it cannot resolve the
// repository.
func prepareMerge(cmd *cobra.Command, deps commandDeps, opts *commandOptions, execOpts *executeOptions, plan planner.Plan, target repo.Repository) (config.Value, repo.Repository, error) {
	ctx, stderr := cmd.Context(), deps.printer(cmd.ErrOrStderr())
	repository, unavailable := resolveRepository(ctx, deps, target)
	if unavailable == nil && deps.operator == nil {
		unavailable = errors.New("no repository capability reader configured")
	}
	method, err := execOpts.preferences.Resolve(repository, execOpts.mergeMethod, cmd.Flags().Changed("merge-method"))
	if err != nil {
		return config.Value{}, repository, err
	}
	methodLine := fmt.Sprintf("Merge method: %s (%s)", method.Method, method.Source)
	if execOpts.dryRun {
		if err := stderr.status(status.DryRun, "%s", methodLine); err != nil {
			return method, repository, err
		}
	}
	if unavailable != nil {
		if !execOpts.dryRun || errors.Is(unavailable, context.Canceled) {
			return method, repository, unavailable
		}
		return method, repository, warnUnverifiedRepository(stderr, unavailable)
	}

	preflight, preflightErr := executor.Preflight(ctx, deps.operator, plan, repository, method.Method, execOpts.dryRun)
	if !execOpts.dryRun && preflightErr == nil {
		if err := stderr.status(status.Started, "Merging %s in %s (merge method: %s)", count(len(plan.Items), "Dependabot PR"), displayRepository(repository), method.Method); err != nil {
			return method, repository, err
		}
	}
	if opts.verbose() {
		if !execOpts.dryRun {
			if err := stderr.line(detail("%s", methodLine)); err != nil {
				return method, repository, err
			}
		}
		if preflight.Capabilities != nil {
			if err := stderr.line(detail("Repository-enabled methods: %s (branch rules still apply)", preflight.Capabilities.MethodList())); err != nil {
				return method, repository, err
			}
		}
	}
	for _, warning := range preflight.Warnings {
		if warning.IsCapabilityRead() {
			if err := warnUnverifiedRepository(stderr, warning); err != nil {
				return method, repository, err
			}
			continue
		}
		if err := stderr.status(status.Warning, "Warning: merge policy unverified: %v", warning); err != nil {
			return method, repository, err
		}
	}
	if preflightErr != nil {
		return method, repository, mergePreflightError(method, preflightErr)
	}
	return method, repository, nil
}

// warnUnverifiedRepository warns that a dry run could not read the repository's merge policy, so
// its repository preferences may be unresolved too.
func warnUnverifiedRepository(stderr printer, err error) error {
	return stderr.status(status.Warning, "Warning: merge policy unverified; repository preferences may be unresolved: %v", err)
}

func mergePreflightError(method config.Value, err error) error {
	if conflict, ok := errors.AsType[*githubcli.MethodNotAllowedError](err); ok && len(conflict.Capabilities.Methods) > 0 {
		return fmt.Errorf("%s: %w; no pull requests were modified; rerun the same command with --merge-method %s, preserving its filters and plan arguments", method.Source, err, conflict.Capabilities.Methods[0])
	}
	return fmt.Errorf("%s: %w; no pull requests were modified", method.Source, err)
}
