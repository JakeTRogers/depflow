package cmd

import (
	"errors"
	"fmt"
	"io"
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
		RunE: func(cmd *cobra.Command, _ []string) error {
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

			if execOpts.planPath != "" {
				if err := rejectFilterFlagsWithPlanFile(cmd); err != nil {
					return err
				}
				res, repository, err := planFromFile(cmd, deps, opts, target, execOpts.planPath)
				if err != nil {
					return err
				}
				return runResolvedPlanFile(cmd, deps, opts, execOpts, res, repository, true)
			}

			criteria, err := execOpts.criteria(cmd, opts)
			if err != nil {
				return err
			}

			if execOpts.edit {
				res, repository, ok, err := planFromEditor(cmd, deps, opts, target, criteria)
				if err != nil || !ok {
					return err
				}
				return runResolvedPlanFile(cmd, deps, opts, execOpts, res, repository, false)
			}

			prs, repository, err := discover(cmd.Context(), deps, opts, target)
			if err != nil {
				return err
			}
			if err := warnUnmatchedEcosystems(deps, cmd.ErrOrStderr(), prs, opts); err != nil {
				return err
			}

			selected := selection.Select(prs, criteria)
			plan, excluded := selected.Plan, selected.Excluded
			if len(excluded) > 0 {
				if err := writeExcludedPRs(cmd.OutOrStdout(), excludedPRsHeading, excluded); err != nil {
					return err
				}
			}
			if err := writeLimitNotice(deps, cmd.OutOrStdout(), len(selected.Deferred), opts.limit); err != nil {
				return err
			}

			if len(plan.Items) == 0 {
				if len(excluded) > 0 {
					if _, err := fmt.Fprintln(cmd.OutOrStdout()); err != nil {
						return fmt.Errorf("writing execute output spacing: %w", err)
					}
					return deps.printStatus(cmd.OutOrStdout(), status.LeftOut, noEligiblePRsMessage)
				}
				return deps.printStatus(cmd.OutOrStdout(), status.LeftOut, noOpenDependabotPRsMessage)
			}

			if len(excluded) > 0 || len(selected.Deferred) > 0 {
				if _, err := fmt.Fprintln(cmd.OutOrStdout()); err != nil {
					return fmt.Errorf("writing execute output spacing: %w", err)
				}
			}

			return runPlan(cmd, deps, opts, execOpts, plan, repository)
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
func runResolvedPlanFile(cmd *cobra.Command, deps commandDeps, opts *commandOptions, execOpts *executeOptions, res planfile.Resolution, repository repo.Repository, reportUnlisted bool) error {
	out := cmd.OutOrStdout()
	if err := writePlanFileNotices(deps, out, res, reportUnlisted); err != nil {
		return err
	}

	if res.Picked == 0 {
		return deps.printStatus(out, status.LeftOut, noPickLinesMessage)
	}
	if len(res.Plan.Items) == 0 {
		return deps.printStatus(out, status.LeftOut, noOpenPickedPRsMessage)
	}

	// Bucket reasons describe the planner's ordering, which the file overrides, so list only
	// the file order.
	if execOpts.dryRun {
		if err := printPlanOrder(out, fmt.Sprintf(dryRunHeaderFormat, len(res.Plan.Items)), res.Plan); err != nil {
			return err
		}
		_, _, err := prepareMerge(cmd, deps, execOpts, res.Plan, repository)
		return err
	}
	if err := printPlanOrder(out, fmt.Sprintf("Processing %d PR(s) in this order:\n", len(res.Plan.Items)), res.Plan); err != nil {
		return err
	}

	return runPlan(cmd, deps, opts, execOpts, res.Plan, repository)
}

// runPlan dry-runs or executes plan against target. A zero target, which discovery could not name,
// is resolved through gh only once there is a plan to run.
func runPlan(cmd *cobra.Command, deps commandDeps, opts *commandOptions, execOpts *executeOptions, plan planner.Plan, target repo.Repository) error {
	if execOpts.dryRun {
		if err := printDryRun(cmd.OutOrStdout(), plan); err != nil {
			return err
		}
	}
	method, repository, err := prepareMerge(cmd, deps, execOpts, plan, target)
	if err != nil || execOpts.dryRun {
		return err
	}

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

	report := &runReport{
		Tracker:   progress.NewTracker(cmd.ErrOrStderr(), len(plan.Items)),
		deps:      deps,
		verbosity: progress.FromCount(opts.verbosity),
		stderr:    cmd.ErrOrStderr(),
	}
	log := progress.NewLogger(report.Above(report.stderr), report.verbosity)

	result, err := executor.Run(cmd.Context(), deps.operator, plan, repository, cfg, log, report)

	report.Stop()
	setAside, notAttempted := result.Remaining(plan)
	if printErr := printResult(cmd.OutOrStdout(), result, notAttempted, execOpts.showTiming); printErr != nil {
		if err != nil {
			return errors.Join(err, printErr)
		}
		return printErr
	}
	if err != nil && len(setAside)+len(notAttempted) > 0 && deps.resumeDir != "" {
		if resumeErr := writeResumePlan(cmd, deps, setAside, notAttempted, repository); resumeErr != nil {
			return errors.Join(err, resumeErr)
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

const dryRunHeaderFormat = "Dry run: %d PR(s) would be processed in this order:\n\n"

func printDryRun(w io.Writer, plan planner.Plan) error {
	if _, err := fmt.Fprintf(w, dryRunHeaderFormat, len(plan.Items)); err != nil {
		return fmt.Errorf("writing dry run header: %w", err)
	}
	for i, item := range plan.Items {
		if _, err := fmt.Fprintf(w, "%d. #%d [%s] %s\n", i+1, item.PR.Number, item.Bucket, sanitize(item.PR.Title)); err != nil {
			return fmt.Errorf("writing dry run item: %w", err)
		}
		if _, err := fmt.Fprintf(w, "   reason: %s\n", sanitize(item.Reason)); err != nil {
			return fmt.Errorf("writing dry run reason: %w", err)
		}
	}
	return nil
}

func printPlanOrder(w io.Writer, header string, plan planner.Plan) error {
	if _, err := io.WriteString(w, header); err != nil {
		return fmt.Errorf("writing plan order header: %w", err)
	}
	for i, item := range plan.Items {
		if _, err := fmt.Fprintf(w, "%d. #%d [%s] %s\n", i+1, item.PR.Number, item.Bucket, sanitize(item.PR.Title)); err != nil {
			return fmt.Errorf("writing plan order item: %w", err)
		}
	}
	return nil
}

func printResult(w io.Writer, result *executor.Result, notAttempted []planner.PlannedPR, showTiming bool) error {
	if result == nil {
		return nil
	}

	if _, err := fmt.Fprintln(w); err != nil {
		return fmt.Errorf("writing execution summary spacing: %w", err)
	}
	if _, err := fmt.Fprintln(w, "Execution Summary"); err != nil {
		return fmt.Errorf("writing execution summary heading: %w", err)
	}
	if _, err := fmt.Fprintln(w, "================="); err != nil {
		return fmt.Errorf("writing execution summary divider: %w", err)
	}

	for _, pr := range result.Processed {
		line := fmt.Sprintf("#%d %s — %s", pr.Item.PR.Number, sanitize(pr.Item.PR.Title), pr.Outcome)
		if showTiming {
			line += fmt.Sprintf(" (%s)", pr.Duration.Round(time.Second))
		}
		if pr.Error != nil {
			line += fmt.Sprintf(" (%s)", sanitizeError(pr.Error))
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return fmt.Errorf("writing execution summary item: %w", err)
		}
	}

	merged := result.Merged()
	failed := result.FailedPRs()
	if _, err := fmt.Fprintf(w, "\nMerged: %d", len(merged)); err != nil {
		return fmt.Errorf("writing execution summary totals: %w", err)
	}
	if len(failed) > 0 {
		if _, err := fmt.Fprintf(w, "  Failed: %s", formatPRNumbers(prNumbers(failed, func(pr executor.PRResult) int { return pr.Item.PR.Number }))); err != nil {
			return fmt.Errorf("writing execution summary failed item: %w", err)
		}
	}
	if _, err := fmt.Fprintln(w); err != nil {
		return fmt.Errorf("writing execution summary trailing newline: %w", err)
	}
	if ciFailed := result.MergedPostMergeCIFailed(); len(ciFailed) > 0 {
		if _, err := fmt.Fprintf(w, "Merged, post-merge CI failed: %s\n", formatPRNumbers(prNumbers(ciFailed, func(pr executor.PRResult) int { return pr.Item.PR.Number }))); err != nil {
			return fmt.Errorf("writing execution summary post-merge CI failures: %w", err)
		}
	}

	return writeNotAttempted(w, notAttempted)
}
