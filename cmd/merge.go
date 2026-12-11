// Merge preference resolution is shared by normal, edited, and saved plans.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/JakeTRogers/depflow/internal/config"
	"github.com/JakeTRogers/depflow/internal/githubcli"
	"github.com/JakeTRogers/depflow/internal/merge"
	"github.com/JakeTRogers/depflow/internal/planner"
	"github.com/JakeTRogers/depflow/internal/repo"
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

// prepareMerge chooses the merge method and checks, before any pull request is modified, that the
// repository and every planned PR allow it. A zero target is first resolved through gh; the
// returned Repository is the one the run uses from then on. A dry run reports checks it cannot
// complete as warnings.
func prepareMerge(cmd *cobra.Command, deps commandDeps, execOpts *executeOptions, plan planner.Plan, target repo.Repository) (config.Value, repo.Repository, error) {
	repository, capabilityErr := resolveRepository(cmd.Context(), deps, target)
	var caps githubcli.MergeCapabilities
	if capabilityErr == nil {
		if deps.operator == nil {
			capabilityErr = errors.New("no repository capability reader configured")
		} else {
			caps, capabilityErr = deps.operator.ReadMergeCapabilities(cmd.Context(), repository)
		}
	}
	method, err := execOpts.preferences.Resolve(repository, execOpts.mergeMethod, cmd.Flags().Changed("merge-method"))
	if err != nil {
		return config.Value{}, repository, err
	}
	if err := printLine(cmd.ErrOrStderr(), fmt.Sprintf("Merge method: %s (%s)", method.Method, sanitize(method.Source))); err != nil {
		return method, repository, err
	}
	if capabilityErr != nil {
		if !execOpts.dryRun || errors.Is(capabilityErr, context.Canceled) {
			return method, repository, capabilityErr
		}
		return method, repository, printLine(cmd.ErrOrStderr(), "Warning: merge policy unverified; repository preferences may be unresolved: "+sanitize(capabilityErr.Error()))
	}
	if err := caps.Require(method.Method); err != nil {
		return method, repository, mergePreflightError(method, err)
	}
	if err := printLine(cmd.ErrOrStderr(), "Repository-enabled methods: "+joinMethods(caps.Methods)+" (branch rules still apply)"); err != nil {
		return method, repository, err
	}
	for _, item := range plan.Items {
		if err := deps.operator.CheckMergeAllowed(cmd.Context(), repository, item.PR.Number, method.Method); err != nil {
			if execOpts.dryRun {
				if _, isMethodNotAllowed := errors.AsType[*githubcli.MethodNotAllowedError](err); !isMethodNotAllowed && !errors.Is(err, githubcli.ErrMergeQueueUnsupported) && !errors.Is(err, context.Canceled) {
					if err := printLine(cmd.ErrOrStderr(), "Warning: merge policy unverified: "+sanitize(err.Error())); err != nil {
						return method, repository, err
					}
					continue
				}
			}
			return method, repository, mergePreflightError(method, err)
		}
	}
	return method, repository, nil
}

func mergePreflightError(method config.Value, err error) error {
	if conflict, ok := errors.AsType[*githubcli.MethodNotAllowedError](err); ok && len(conflict.Capabilities.Methods) > 0 {
		return fmt.Errorf("%s: %w; no pull requests were modified; rerun the same command with --merge-method %s, preserving its filters and plan arguments", method.Source, err, conflict.Capabilities.Methods[0])
	}
	return fmt.Errorf("%s: %w; no pull requests were modified", method.Source, err)
}

// joinMethods lists methods by name, separated by commas.
func joinMethods(methods []merge.Method) string {
	names := make([]string, 0, len(methods))
	for _, method := range methods {
		names = append(names, method.String())
	}
	return strings.Join(names, ", ")
}
