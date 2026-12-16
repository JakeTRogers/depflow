package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/planfile"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
	"github.com/JakeTRogers/depflow/v3/internal/status"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// resumeRootFlags are the root persistent flags a resumed run must repeat. The hint places them
// before the execute subcommand.
var resumeRootFlags = []string{
	"repo",
	"config",
	"verbose",
}

// resumeExecuteFlags are the execute flags a resumed run must repeat to behave the same way. The
// hint places them after the execute subcommand, which rejects them anywhere else. Filter flags
// are left out because a plan file already fixes which PRs run.
var resumeExecuteFlags = []string{
	"merge-method",
	"admin",
	"poll-interval",
	"check-timeout",
	"post-merge-delay",
	"post-merge-timeout",
	"require-post-merge-ci",
	"skip-failed",
	"show-checks",
	"show-timing",
}

// writeResumePlan saves the PRs a stopped run left, set-aside PRs first and then those not
// attempted, as a plan file and prints how to continue from it.
func writeResumePlan(cmd *cobra.Command, deps commandDeps, setAside, notAttempted []planner.PlannedPR, repository repo.Repository) error {
	resume := slices.Concat(setAside, notAttempted)
	file, err := os.CreateTemp(deps.resumeDir, "depflow-resume-*.txt")
	if err != nil {
		return fmt.Errorf("creating resume plan: %w", err)
	}
	writeErr := planfile.Write(file, repository.String(), time.Now(), resume, nil)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("saving resume plan %s: %w", file.Name(), err)
	}

	hint := resumeHint(cmd, file.Name(), cmp.Or(deps.resumeGOOS, runtime.GOOS))
	switch {
	case len(setAside) == 1:
		hint += fmt.Sprintf("\n   #%d is listed first. To leave it out, change its line to skip.", setAside[0].PR.Number)
	case len(setAside) > 1:
		hint += fmt.Sprintf("\n   %s are listed first. To leave one out, change its line to skip.", formatPRNumbers(plannedNumbers(setAside)))
	}
	if err := deps.printStatus(cmd.OutOrStdout(), status.PlanWritten, "%s", hint); err != nil {
		return fmt.Errorf("writing resume hint: %w", err)
	}
	return nil
}

func resumeHint(cmd *cobra.Command, path, goos string) string {
	shell := ""
	if goos == "windows" {
		shell = " in PowerShell"
	}
	return fmt.Sprintf("To continue, run%s: depflow%s execute%s --plan %s", shell,
		resumeFlagArgs(cmd, resumeRootFlags, goos), resumeFlagArgs(cmd, resumeExecuteFlags, goos), shellQuote(path, goos))
}

// resumeFlagArgs renders the explicitly set flags named in names as command-line arguments.
func resumeFlagArgs(cmd *cobra.Command, names []string, goos string) string {
	var builder strings.Builder
	for _, name := range names {
		flag := cmd.Flags().Lookup(name)
		if flag == nil || !flag.Changed {
			continue
		}
		builder.WriteString(" " + flagArg(flag, goos))
	}
	return builder.String()
}

func flagArg(flag *pflag.Flag, goos string) string {
	if flag.Value.Type() == "bool" && flag.Value.String() == "true" {
		return "--" + flag.Name
	}
	return "--" + flag.Name + "=" + shellQuote(flag.Value.String(), goos)
}

// shellQuote quotes value for PowerShell on Windows and POSIX shells elsewhere.
func shellQuote(value, goos string) string {
	if goos == "windows" {
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}
	if value != "" && strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=@%+,") == "" {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// prNumbers returns the PR number that number reads from each of values, in order.
func prNumbers[T any](values []T, number func(T) int) []int {
	numbers := make([]int, 0, len(values))
	for _, value := range values {
		numbers = append(numbers, number(value))
	}
	return numbers
}

func plannedNumbers(planned []planner.PlannedPR) []int {
	return prNumbers(planned, func(item planner.PlannedPR) int { return item.PR.Number })
}
