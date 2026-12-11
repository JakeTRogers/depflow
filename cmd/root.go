// Package cmd wires the depflow Cobra command tree and shared CLI helpers.
package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/JakeTRogers/depflow/internal/dependabot"
	"github.com/JakeTRogers/depflow/internal/executor"
	"github.com/JakeTRogers/depflow/internal/githubcli"
	"github.com/JakeTRogers/depflow/internal/repo"
	"github.com/spf13/cobra"
)

type prLister interface {
	ListOpenPullRequests(ctx context.Context, repository repo.Repository, limit int) ([]githubcli.PullRequest, error)
	FirstCommitMessages(ctx context.Context, repository repo.Repository, numbers []int) (map[int]string, error)
}

type prOperator interface {
	executor.Operator
	ReadMergeCapabilities(ctx context.Context, repository repo.Repository) (githubcli.MergeCapabilities, error)
}

type repoResolver interface {
	ResolveRepo(ctx context.Context) (repo.Repository, error)
}

type alertLister interface {
	ListOpenDependabotAlerts(ctx context.Context, repository repo.Repository) ([]githubcli.DependabotAlert, error)
}

type commandDeps struct {
	lister   prLister
	operator prOperator
	resolver repoResolver
	editor   planEditor
	// alerts reads Dependabot security alerts; nil leaves every PR's security status unknown.
	alerts alertLister
	// resumeDir is where execute writes a resume plan after stopping early; empty disables it.
	resumeDir string
	// getenv reads the environment, such as GH_HOST; nil reads an empty environment.
	getenv func(string) string
}

type commandOptions struct {
	configPath          string
	repo                string
	limit               int
	verbosity           int
	ecosystems          []string
	excludeEcosystems   []string
	dependencies        []string
	excludeDependencies []string
	requireLabels       []string
	excludeLabels       []string
	dependencyTypes     []dependabot.DependencyType
	skipGrouped         bool
	securityOnly        bool
}

const defaultPullRequestLimit = 100

func defaultDeps() (commandDeps, error) {
	client := githubcli.NewLazyClient()

	return commandDeps{
		lister:    client,
		operator:  client,
		resolver:  client,
		editor:    newTerminalEditor(),
		alerts:    client,
		resumeDir: os.TempDir(),
		getenv:    os.Getenv,
	}, nil
}

func newRootCommand(deps commandDeps) *cobra.Command {
	opts := &commandOptions{limit: defaultPullRequestLimit}

	cmd := &cobra.Command{
		Use:           "depflow",
		Short:         "Discover, plan, and execute Dependabot PR processing",
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	cmd.PersistentFlags().StringVar(&opts.repo, "repo", "", "GitHub repository in [HOST/]OWNER/REPO format")
	cmd.PersistentFlags().StringVar(&opts.configPath, "config", "", "use this YAML preferences file instead of the user default")
	cmd.PersistentFlags().IntVar(&opts.limit, "limit", defaultPullRequestLimit, "maximum number of Dependabot pull requests to return after filtering")
	cmd.PersistentFlags().CountVarP(&opts.verbosity, "verbose", "v", "increase log verbosity (-v info, -vv debug, -vvv trace)")
	cmd.PersistentFlags().StringSliceVar(&opts.ecosystems, "ecosystem", nil, "only include PRs from these ecosystems (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.excludeEcosystems, "exclude-ecosystem", nil, "exclude PRs from these ecosystems (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.dependencies, "dependency", nil, "only include PRs whose dependency name contains one of these substrings (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.excludeDependencies, "exclude-dependency", nil, "exclude PRs whose dependency name contains one of these substrings (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.requireLabels, "require-label", nil, "only include PRs that have all of these labels (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.excludeLabels, "exclude-label", nil, "exclude PRs that have any of these labels (repeatable or comma-separated)")
	cmd.PersistentFlags().Var(dependencyTypesFlag{types: &opts.dependencyTypes}, "dependency-type", "only include PRs of these dependency types: production, development, indirect, unknown (repeatable or comma-separated)")
	if err := cmd.RegisterFlagCompletionFunc("dependency-type", dependencyTypeCompletions); err != nil {
		panic(err)
	}
	cmd.PersistentFlags().BoolVar(&opts.skipGrouped, "skip-grouped", false, "exclude grouped Dependabot updates")
	cmd.PersistentFlags().BoolVar(&opts.securityOnly, "security-only", false, "only include PRs that update a package with an open Dependabot security alert")

	cmd.AddCommand(newScanCommand(deps, opts))
	cmd.AddCommand(newPlanCommand(deps, opts))
	cmd.AddCommand(newExecuteCommand(deps, opts))
	cmd.AddCommand(newVersionCommand())
	cmd.AddCommand(newConfigCommand(deps, opts))

	return cmd
}

// Execute runs the root command and exits non-zero on failure.
func Execute() {
	if err := execute(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, sanitize(err.Error()))
		os.Exit(1)
	}
}

func execute() error {
	deps, err := defaultDeps()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rootCmd := newRootCommand(deps)
	if err := rootCmd.ExecuteContext(ctx); err != nil {
		return err
	}

	return nil
}
