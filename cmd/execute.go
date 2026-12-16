package cmd

import (
	"errors"
	"fmt"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/config"
	"github.com/JakeTRogers/depflow/v3/internal/executor"
	"github.com/JakeTRogers/depflow/v3/internal/planfile"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
	"github.com/JakeTRogers/depflow/v3/internal/progress"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
	"github.com/JakeTRogers/depflow/v3/internal/selection"
	"github.com/JakeTRogers/depflow/v3/internal/status"
	"github.com/spf13/cobra"
)

type executeOptions struct {
	defaultFilterFlags
	mergeMethod      string
	preferences      config.Document
	dryRun           bool
	admin            bool
	pollInterval     time.Duration
	checkTimeout     time.Duration
	postMergeDelay   time.Duration
	postMergeTimeout time.Duration
	requirePostMerge bool
	skipFailed       bool
	showChecks       bool
	showTiming       bool
	edit             bool
	planPath         string
}

// usesPlanFile reports whether the order of the run comes from a plan file, the one --edit writes
// included.
func (o *executeOptions) usesPlanFile() bool {
	return o.edit || o.planPath != ""
}

const minPollInterval = 5 * time.Second

// checkRegistrationGrace is how long execute gives GitHub to register checks for a PR that
// reports none, or whose branch was just updated, before trusting the reported check state.
const checkRegistrationGrace = 30 * time.Second

// rebaseAcknowledgementGrace is how long execute gives Dependabot to acknowledge a Dependabot
// rebase request before the PR fails because Dependabot ignored it. Dependabot acknowledges a
// request it accepts within seconds.
const rebaseAcknowledgementGrace = time.Minute

// postMergeRunGrace is how long execute waits for a merge commit to start any workflow run before
// continuing with a warning; --require-post-merge-ci turns that into a failure instead.
const postMergeRunGrace = 2 * time.Minute

func newExecuteCommand(deps commandDeps, opts *commandOptions) *cobra.Command {
	execOpts := &executeOptions{}

	cmd := &cobra.Command{
		Use:   "execute",
		Short: "Process Dependabot PRs in planned order",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) (err error) {
			if execOpts.edit && execOpts.planPath != "" {
				return errors.New("--edit cannot be combined with --plan; edit the plan file directly, then run execute --plan")
			}
			if err := validateExecuteOptions(execOpts); err != nil {
				return err
			}
			target, err := targetRepository(deps, opts)
			if err != nil {
				return err
			}
			document, _, err := loadPreferences(opts)
			if err != nil {
				return err
			}
			execOpts.preferences = document
			if _, err := document.Resolve(repo.Repository{}, execOpts.mergeMethod, cmd.Flags().Changed("merge-method")); err != nil {
				return err
			}

			out, stderr := deps.printer(cmd.OutOrStdout()), deps.printer(cmd.ErrOrStderr())
			if !execOpts.dryRun {
				// Output that can't be written doesn't stop a run, neither before its first PR nor halfway
				// through them. What stdout lost is reported when the run ends; what stderr lost is dropped,
				// as the log does.
				if deps.survivePipes != nil {
					deps.survivePipes()
				}
				out.lost, stderr.lost = new(error), new(error)
				defer func() { err = errors.Join(err, *out.lost) }()
			}

			if execOpts.planPath != "" {
				if err := rejectFilterFlagsWithPlanFile(cmd); err != nil {
					return err
				}
				res, repository, err := planFromFile(cmd, deps, opts, target, execOpts.planPath)
				if err != nil {
					return err
				}
				return runResolvedPlanFile(cmd, deps, opts, execOpts, out, stderr, res, repository, true)
			}

			criteria, err := execOpts.criteria(cmd, opts)
			if err != nil {
				return err
			}

			if execOpts.edit {
				res, repository, ok, err := planFromEditor(cmd, deps, opts, out, stderr, target, criteria)
				if err != nil || !ok {
					return err
				}
				return runResolvedPlanFile(cmd, deps, opts, execOpts, out, stderr, res, repository, false)
			}

			prs, repository, err := discover(cmd.Context(), deps, opts, target)
			if err != nil {
				return err
			}
			if err := warnUnmatchedEcosystems(stderr, prs, opts); err != nil {
				return err
			}

			selected := selection.Select(prs, criteria)
			if len(selected.Plan.Items) > 0 {
				return runPlan(cmd, deps, opts, execOpts, out, stderr, selected, repository)
			}
			if err := writeExcludedAndDeferred(out, selected, opts.limit, opts.verbose()); err != nil {
				return err
			}
			if len(selected.Excluded) > 0 {
				return out.status(status.LeftOut, noEligiblePRsMessage)
			}
			return out.status(status.LeftOut, noOpenDependabotPRsMessage)
		},
	}

	cmd.Flags().BoolVar(&execOpts.dryRun, "dry-run", false, "show planned order without executing")
	cmd.Flags().StringVar(&execOpts.mergeMethod, "merge-method", "", "PR merge method: merge, squash, rebase (flag > environment > repo > global > merge)")
	if err := cmd.RegisterFlagCompletionFunc("merge-method", mergeMethodCompletions(deps, opts)); err != nil {
		panic(err)
	}
	cmd.Flags().BoolVar(&execOpts.edit, "edit", false, "edit the plan in $VISUAL/$EDITOR before executing (reorder lines, pick or skip PRs)")
	cmd.Flags().StringVar(&execOpts.planPath, "plan", "", "execute a plan `FILE` written by depflow plan -o (- reads stdin)")
	execOpts.register(cmd, "include draft Dependabot PRs in execution")
	cmd.Flags().BoolVar(&execOpts.admin, "admin", false, "bypass branch protection rules using GitHub admin privileges")
	cmd.Flags().DurationVar(&execOpts.pollInterval, "poll-interval", 30*time.Second, "CI status polling interval")
	cmd.Flags().DurationVar(&execOpts.checkTimeout, "check-timeout", 30*time.Minute, "maximum wait for a PR's Dependabot rebase, and separately for its CI checks")
	cmd.Flags().DurationVar(&execOpts.postMergeDelay, "post-merge-delay", 10*time.Second, "delay before checking post-merge CI")
	cmd.Flags().DurationVar(&execOpts.postMergeTimeout, "post-merge-timeout", 30*time.Minute, "maximum wait for post-merge CI")
	cmd.Flags().BoolVar(&execOpts.requirePostMerge, "require-post-merge-ci", false, "fail if a merge commit starts no workflow runs instead of continuing with a warning")
	cmd.Flags().BoolVar(&execOpts.skipFailed, "skip-failed", false, "set aside a PR whose checks fail or time out, that conflicts, or whose Dependabot rebase is ignored or never lands, and continue with the rest")
	cmd.Flags().BoolVar(&execOpts.showChecks, "show-checks", false, "show per-check pass/pending/fail detail while waiting")
	cmd.Flags().BoolVar(&execOpts.showTiming, "show-timing", false, "show elapsed wait time and per-PR duration")

	return cmd
}

// runResolvedPlanFile reports what changed since a plan file was written, then dry-runs or
// executes it in file order.
func runResolvedPlanFile(cmd *cobra.Command, deps commandDeps, opts *commandOptions, execOpts *executeOptions, out, stderr printer, res planfile.Resolution, repository repo.Repository, reportUnlisted bool) error {
	if err := writePlanFileNotices(out, res, reportUnlisted); err != nil {
		return err
	}

	if res.Picked == 0 {
		return out.status(status.LeftOut, noPickLinesMessage)
	}
	if len(res.Plan.Items) == 0 {
		return out.status(status.LeftOut, noOpenPickedPRsMessage)
	}

	return runPlan(cmd, deps, opts, execOpts, out, stderr, selection.Result{Plan: res.Plan}, repository)
}

// runPlan dry-runs or executes the plan in selected against target, and says which PRs selected
// left out of it. A zero target, which discovery could not name, is resolved through gh only once
// there is a plan to run. Unless it is a dry run, out and stderr have to take the errors of their
// writes, and the caller reports what out lost.
func runPlan(cmd *cobra.Command, deps commandDeps, opts *commandOptions, execOpts *executeOptions, out, stderr printer, selected selection.Result, target repo.Repository) error {
	plan := selected.Plan
	if execOpts.dryRun {
		if err := writeExcludedAndDeferred(out, selected, opts.limit, opts.verbose()); err != nil {
			return err
		}
		// A reason describes the planner's order, which a plan file overrides.
		if err := writeDryRun(out, plan, opts.verbose() && !execOpts.usesPlanFile()); err != nil {
			return err
		}
		_, _, err := prepareMerge(cmd, deps, stderr, opts, execOpts, plan, target)
		return err
	}

	method, repository, err := prepareMerge(cmd, deps, stderr, opts, execOpts, plan, target)
	if err != nil {
		return err
	}
	if opts.verbose() {
		_ = writeOrder(out, plan)
	}
	_ = writeExcludedAndDeferred(out, selected, opts.limit, opts.verbose())

	cfg := executor.Config{
		MergeMethod:                method.Method,
		Admin:                      execOpts.admin,
		PollInterval:               execOpts.pollInterval,
		CheckTimeout:               execOpts.checkTimeout,
		CheckGrace:                 checkRegistrationGrace,
		RebaseAcknowledgementGrace: rebaseAcknowledgementGrace,
		PostMergeDelay:             execOpts.postMergeDelay,
		PostMergeTimeout:           execOpts.postMergeTimeout,
		PostMergeGrace:             postMergeRunGrace,
		RequirePostMergeCI:         execOpts.requirePostMerge,
		ShowChecks:                 execOpts.showChecks,
		ShowTiming:                 execOpts.showTiming,
		SkipFailed:                 execOpts.skipFailed,
	}

	tracker := progress.NewTracker(cmd.ErrOrStderr(), len(plan.Items))
	report := &runReport{
		Tracker:    tracker,
		verbosity:  progress.FromCount(opts.verbosity),
		showTiming: execOpts.showTiming,
		stdout:     out.above(tracker),
		stderr:     stderr.above(tracker),
	}
	log := progress.NewLogger(report.stderr.w, report.verbosity)

	result, err := executor.Run(cmd.Context(), deps.operator, plan, repository, cfg, log, report)

	report.Stop()
	setAside, notAttempted := result.Remaining(plan)
	_ = writeSummary(out, result, notAttempted)
	if err != nil && len(setAside)+len(notAttempted) > 0 && deps.resumeDir != "" {
		hint, resumeErr := writeResumePlan(cmd, deps, setAside, notAttempted, repository)
		if resumeErr != nil {
			return errors.Join(err, resumeErr)
		}
		_ = out.status(status.PlanWritten, "%s", hint)
		if *out.lost != nil {
			// Nothing but the hint says where the resume plan is, and stdout may not have it.
			_ = stderr.status(status.PlanWritten, "%s", hint)
		}
	}
	return err
}

func validateExecuteOptions(opts *executeOptions) error {
	checks := []struct {
		flag  string
		value time.Duration
	}{
		{flag: "poll-interval", value: opts.pollInterval},
		{flag: "check-timeout", value: opts.checkTimeout},
		{flag: "post-merge-delay", value: opts.postMergeDelay},
		{flag: "post-merge-timeout", value: opts.postMergeTimeout},
	}

	for _, check := range checks {
		if check.value <= 0 {
			return fmt.Errorf("flag --%s must be greater than zero", check.flag)
		}
	}

	if opts.pollInterval < minPollInterval {
		return fmt.Errorf("flag --poll-interval must be at least %s", minPollInterval)
	}
	if opts.checkTimeout <= opts.pollInterval {
		return fmt.Errorf("flag --check-timeout must be greater than --poll-interval")
	}
	if opts.postMergeTimeout <= opts.pollInterval {
		return fmt.Errorf("flag --post-merge-timeout must be greater than --poll-interval")
	}

	return nil
}

// writeDryRun prints the order a run would process plan in and, when reasons is set, why each PR has
// its place.
func writeDryRun(out printer, plan planner.Plan, reasons bool) error {
	if err := out.status(status.DryRun, "Dry run: %s would be processed in this order:", count(len(plan.Items), "PR")); err != nil {
		return err
	}
	for i, item := range plan.Items {
		line := orderLine(i, item)
		if reasons {
			line += "\n   reason: " + sanitize(oneLine(item.Reason))
		}
		if err := out.line(line); err != nil {
			return err
		}
	}
	return nil
}

// writeOrder prints the order a run processes plan in, as a detail of the run.
func writeOrder(out printer, plan planner.Plan) error {
	if err := out.line(detail("Order:")); err != nil {
		return err
	}
	for i, item := range plan.Items {
		if err := out.line(detail("%s", orderLine(i, item))); err != nil {
			return err
		}
	}
	return nil
}
