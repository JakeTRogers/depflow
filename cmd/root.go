// Package cmd wires the depflow Cobra command tree and shared CLI helpers.
package cmd

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/JakeTRogers/depflow/v3/internal/discovery"
	"github.com/JakeTRogers/depflow/v3/internal/executor"
	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/progress"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
	"github.com/JakeTRogers/depflow/v3/internal/status"
	"github.com/spf13/cobra"
)

type repoResolver interface {
	ResolveRepo(ctx context.Context) (repo.Repository, error)
}

type commandDeps struct {
	// lister reads the open PRs, first commits and Dependabot alerts that discovery classifies.
	lister   discovery.Source
	operator executor.Operator
	resolver repoResolver
	editor   planEditor
	// resumeDir is where execute writes a resume plan after stopping early; empty disables it.
	resumeDir string
	// resumeGOOS is the operating system whose shell syntax the resume hint uses; empty means runtime.GOOS.
	resumeGOOS string
	// getenv reads the environment, such as GH_HOST; nil reads an empty environment.
	getenv func(string) string
	// isTerminal reports whether an output stream is a terminal that can show color; nil means that
	// none is.
	isTerminal func(io.Writer) bool
	// survivePipes makes a write to a closed stdout or stderr fail, where it would otherwise end the
	// process; nil leaves that as it is.
	survivePipes func()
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
	dependencyTypes     []string
	skipGrouped         bool
	securityOnly        bool
}

// verbose reports whether to print the details that -v adds, which the debug log goes with too.
func (o *commandOptions) verbose() bool {
	return progress.FromCount(o.verbosity) >= progress.Verbose
}

const defaultPullRequestLimit = 100

func defaultDeps() commandDeps {
	client := githubcli.NewLazyClient()

	return commandDeps{
		lister:       client,
		operator:     client,
		resolver:     client,
		editor:       newTerminalEditor(),
		resumeDir:    os.TempDir(),
		getenv:       os.Getenv,
		isTerminal:   status.IsTerminal,
		survivePipes: survivePipes,
	}
}

// survivePipes makes a write to a closed stdout or stderr fail, where SIGPIPE would otherwise end
// the process, until it exits. It receives the signal rather than ignoring it, since gh would
// inherit an ignored signal, but not a received one.
func survivePipes() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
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
	cmd.PersistentFlags().CountVarP(&opts.verbosity, "verbose", "v", "show more of a run: its details and the steps of each PR (-v), or the debug log (-vv)")
	cmd.PersistentFlags().StringSliceVar(&opts.ecosystems, "ecosystem", nil, "only include PRs from these ecosystems (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.excludeEcosystems, "exclude-ecosystem", nil, "exclude PRs from these ecosystems (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.dependencies, "dependency", nil, "only include PRs whose dependency name contains one of these substrings (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.excludeDependencies, "exclude-dependency", nil, "exclude PRs whose dependency name contains one of these substrings (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.requireLabels, "require-label", nil, "only include PRs that have all of these labels (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.excludeLabels, "exclude-label", nil, "exclude PRs that have any of these labels (repeatable or comma-separated)")
	cmd.PersistentFlags().StringSliceVar(&opts.dependencyTypes, "dependency-type", nil, "only include PRs of these dependency types: production, development, indirect, unknown (repeatable or comma-separated)")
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
	deps := defaultDeps()
	if err := execute(deps); err != nil {
		reportError(deps.printer(os.Stderr), err)
		os.Exit(1)
	}
}

func execute(deps commandDeps) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return newRootCommand(deps).ExecuteContext(ctx)
}
