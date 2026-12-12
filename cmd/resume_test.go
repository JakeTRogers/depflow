package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/executor"
	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
	"github.com/JakeTRogers/depflow/v3/internal/planfile"
	"github.com/spf13/cobra"
)

func TestShellQuote(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		goos  string
		want  string
	}{
		{input: "/tmp/depflow-resume-1.txt", goos: "linux", want: "/tmp/depflow-resume-1.txt"},
		{input: "owner/repo", goos: "linux", want: "owner/repo"},
		{input: "5s", goos: "linux", want: "5s"},
		{input: "/my plans/p.txt", goos: "linux", want: "'/my plans/p.txt'"},
		{input: "it's", goos: "linux", want: `'it'\''s'`},
		{goos: "linux", want: "''"},
		{input: "/my plans/it's.txt", goos: "darwin", want: `'/my plans/it'\''s.txt'`},
		{input: `C:\Temp\depflow-resume-1.txt`, goos: "windows", want: `'C:\Temp\depflow-resume-1.txt'`},
		{input: `C:\my plans\it's.txt`, goos: "windows", want: `'C:\my plans\it''s.txt'`},
		{input: `C:\$HOME\%TEMP%\a&b.txt`, goos: "windows", want: `'C:\$HOME\%TEMP%\a&b.txt'`},
		{input: "owner/repo", goos: "windows", want: "'owner/repo'"},
		{input: "5s", goos: "windows", want: "'5s'"},
		{goos: "windows", want: "''"},
	}
	for _, tc := range tests {
		if got := shellQuote(tc.input, tc.goos); got != tc.want {
			t.Errorf("shellQuote(%q, %q) = %q, want %q", tc.input, tc.goos, got, tc.want)
		}
	}
}

func TestResumeHint(t *testing.T) {
	t.Parallel()

	tests := []struct {
		goos   string
		path   string
		config string
		want   string
	}{
		{
			goos:   "linux",
			path:   "/my plans/it's.txt",
			config: "/config files/settings.yaml",
			want:   `To continue, run: depflow --repo=owner/repo --config='/config files/settings.yaml' execute --admin --show-timing=false --plan '/my plans/it'\''s.txt'`,
		},
		{
			goos:   "windows",
			path:   `C:\my plans\it's.txt`,
			config: `C:\config files\it's.yaml`,
			want:   `To continue, run in PowerShell: depflow --repo='owner/repo' --config='C:\config files\it''s.yaml' execute --admin --show-timing='false' --plan 'C:\my plans\it''s.txt'`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.goos, func(t *testing.T) {
			t.Parallel()

			cmd := &cobra.Command{}
			cmd.Flags().String("repo", "", "")
			cmd.Flags().String("config", "", "")
			cmd.Flags().Bool("admin", false, "")
			cmd.Flags().Bool("show-timing", false, "")
			for name, value := range map[string]string{"repo": "owner/repo", "config": tc.config, "admin": "true", "show-timing": "false"} {
				if err := cmd.Flags().Set(name, value); err != nil {
					t.Fatalf("setting %s: %v", name, err)
				}
			}
			if got := resumeHint(cmd, tc.path, tc.goos); got != tc.want {
				t.Fatalf("resumeHint() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExecuteWritesResumePlanAfterFailure(t *testing.T) {
	t.Parallel()

	// planFileFixture plans #13, #10, #11; #13 fails CI, so #10 and #11 are never attempted.
	failing := fakeGitHub(planFileFixture())
	failCI(failing, 13)
	dir := filepath.Join(t.TempDir(), "my plans")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	run := runWithDeps(t, commandDeps{lister: planFileFixture(), operator: failing, resumeDir: dir}, "",
		"--repo", "owner/repo", "execute", "--merge-method", "squash", "--show-timing", "--poll-interval", "5s")
	if !errors.Is(run.err, executor.ErrExecutionFailed) {
		t.Fatalf("error = %v, want ErrExecutionFailed", run.err)
	}

	hintPrefix := "To continue, run: depflow --repo=owner/repo execute --merge-method=squash --poll-interval=5s --show-timing --plan "
	if runtime.GOOS == "windows" {
		hintPrefix = "To continue, run in PowerShell: depflow --repo='owner/repo' execute --merge-method='squash' --poll-interval='5s' --show-timing --plan "
	}
	for _, fragment := range []string{
		"Not attempted: #10, #11\n",
		"Resume plan for 3 PR(s) written to ",
		"(#13 failed and is listed first; change it to skip to leave it out).\n",
		hintPrefix,
	} {
		if !strings.Contains(run.stdout, fragment) {
			t.Fatalf("stdout missing %q:\n%s", fragment, run.stdout)
		}
	}

	path, parsed := readResumePlan(t, dir)
	if !strings.Contains(run.stdout, hintPrefix+shellQuote(path, runtime.GOOS)+"\n") {
		t.Fatalf("resume hint missing quoted path %s:\n%s", path, run.stdout)
	}
	if picks := pickNumbers(parsed); parsed.Repo != "github.com/owner/repo" || !reflect.DeepEqual(picks, []int{13, 10, 11}) {
		t.Fatalf("resume plan repo = %q picks = %v, want github.com/owner/repo [13 10 11]", parsed.Repo, picks)
	}

	resumed := runWithDeps(t, commandDeps{lister: planFileFixture(), operator: githubtest.New()}, "",
		"--repo", "owner/repo", "execute", "--plan", path, "--dry-run")
	if resumed.err != nil || !strings.Contains(resumed.stdout, "Dry run: 3 PR(s) would be processed in this order:") || !strings.Contains(resumed.stdout, "1. #13 [ci]") {
		t.Fatalf("resumed dry run = %v:\n%s", resumed.err, resumed.stdout)
	}
}

// readResumePlan parses the one resume plan written to dir.
func readResumePlan(t *testing.T, dir string) (string, planfile.File) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("resume files = %v, error = %v, want one file", entries, err)
	}
	path := filepath.Join(dir, entries[0].Name())
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	parsed, err := planfile.Parse(file)
	if closeErr := file.Close(); closeErr != nil {
		t.Fatalf("Close() error = %v", closeErr)
	}
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	return path, parsed
}

// pickNumbers lists the PR numbers plan picks, in order.
func pickNumbers(plan planfile.File) []int {
	var picks []int
	for _, entry := range plan.Picks() {
		picks = append(picks, entry.Number)
	}
	return picks
}

func TestExecuteLeavesPostMergeCIFailureOutOfResumePlan(t *testing.T) {
	t.Parallel()

	// planFileFixture plans #13, #10, #11: #13 merges, then its post-merge CI fails and stops the run.
	operator := fakeGitHub(planFileFixture())
	operator.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "failure"})
	dir := t.TempDir()
	run := runWithDeps(t, commandDeps{lister: planFileFixture(), operator: operator, resumeDir: dir}, "",
		"--repo", "owner/repo", "execute", "--post-merge-delay", "1ms")
	if !errors.Is(run.err, executor.ErrExecutionFailed) {
		t.Fatalf("error = %v, want ErrExecutionFailed", run.err)
	}
	if merges := fmt.Sprint(operator.Calls(githubtest.OpMerge)); merges != "[merge #13]" {
		t.Fatalf("merges = %s, want only #13", merges)
	}

	for _, fragment := range []string{
		"#13 Bump actions/checkout from 4.1.0 to 4.1.1 — merged, post-merge CI failed (",
		"\nMerged: 0\nMerged, post-merge CI failed: #13\nNot attempted: #10, #11\n",
		"Resume plan for 2 PR(s) written to ",
	} {
		if !strings.Contains(run.stdout, fragment) {
			t.Fatalf("stdout missing %q:\n%s", fragment, run.stdout)
		}
	}
	if strings.Contains(run.stdout, "Failed:") || strings.Contains(run.stdout, "listed first") {
		t.Fatalf("summary or resume note lists merged #13 as failed:\n%s", run.stdout)
	}
	if _, parsed := readResumePlan(t, dir); !reflect.DeepEqual(pickNumbers(parsed), []int{10, 11}) {
		t.Fatalf("resume plan picks = %v, want [10 11]", pickNumbers(parsed))
	}
}

func TestExecuteReportsPRClosedDuringRun(t *testing.T) {
	t.Parallel()

	// planFileFixture plans #13, #10, #11; #10 is closed after it was planned.
	operator := fakeGitHub(planFileFixture())
	operator.Close(10)
	dir := t.TempDir()
	run := runWithDeps(t, commandDeps{lister: planFileFixture(), operator: operator, resumeDir: dir}, "",
		"--repo", "owner/repo", "execute", "--post-merge-delay", "1ms")
	if run.err != nil {
		t.Fatalf("Execute() error = %v\n%s", run.err, run.stdout)
	}
	if merges := fmt.Sprint(operator.Calls(githubtest.OpMerge)); merges != "[merge #13 merge #11]" {
		t.Fatalf("merges = %s, want #13 and #11", merges)
	}
	for _, fragment := range []string{
		"#10 Bump lodash from 4.17.20 to 4.17.21 — closed during run\n",
		"Merged: 2\n",
	} {
		if !strings.Contains(run.stdout, fragment) {
			t.Fatalf("stdout missing %q:\n%s", fragment, run.stdout)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("resume files = %v, error = %v; want none", entries, err)
	}
}

func TestExecuteWritesNoResumePlanAfterSuccess(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	run := runWithDeps(t, commandDeps{lister: planFileFixture(), operator: fakeGitHub(planFileFixture()), resumeDir: dir}, "",
		"--repo", "owner/repo", "--limit", "1", "execute")
	if run.err != nil {
		t.Fatalf("Execute() error = %v\n%s", run.err, run.stdout)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 || strings.Contains(run.stdout, "Resume plan") || strings.Contains(run.stdout, "Not attempted") {
		t.Fatalf("successful run left resume output: entries=%v err=%v\n%s", entries, err, run.stdout)
	}
}

func TestExecuteSkipFailedContinuesAndResumesFailedPRs(t *testing.T) {
	t.Parallel()

	// planFileFixture plans #13, #10, #11: #13 fails CI and is set aside, #10 and #11 merge.
	operator := fakeGitHub(planFileFixture())
	failCI(operator, 13)
	dir := t.TempDir()
	run := runWithDeps(t, commandDeps{lister: planFileFixture(), operator: operator, resumeDir: dir}, "",
		"--repo", "owner/repo", "execute", "--skip-failed", "--post-merge-delay", "1ms")
	if !errors.Is(run.err, executor.ErrExecutionFailed) || !strings.Contains(run.err.Error(), "1 PR(s) set aside after failing: #13") {
		t.Fatalf("error = %v, want set-aside error", run.err)
	}
	if merges := fmt.Sprint(operator.Calls(githubtest.OpMerge)); merges != "[merge #10 merge #11]" {
		t.Fatalf("merges = %s, want #10 and #11", merges)
	}
	hintPrefix := "To continue, run: depflow --repo=owner/repo execute --post-merge-delay=1ms --skip-failed --plan "
	if runtime.GOOS == "windows" {
		hintPrefix = "To continue, run in PowerShell: depflow --repo='owner/repo' execute --post-merge-delay='1ms' --skip-failed --plan "
	}
	for _, fragment := range []string{
		"Merged: 2  Failed: #13\n",
		"Resume plan for 1 PR(s) written to ",
		"(#13 failed and is listed first; change it to skip to leave it out).\n",
		hintPrefix,
	} {
		if !strings.Contains(run.stdout, fragment) {
			t.Fatalf("stdout missing %q:\n%s", fragment, run.stdout)
		}
	}
	if strings.Contains(run.stdout, "Not attempted") {
		t.Fatalf("every PR was attempted:\n%s", run.stdout)
	}
}

func TestResumeHintRunsThroughCobra(t *testing.T) {
	t.Parallel()

	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			t.Parallel()

			// planFileFixture plans #13, #10, #11. --admin lets a failed pre-merge check through, so #13
			// merges and its post-merge CI failure stops the run, leaving #10 and #11 unattempted.
			operator := fakeGitHub(planFileFixture())
			operator.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "failure"})
			run := runWithDeps(t, commandDeps{lister: planFileFixture(), operator: operator, resumeDir: t.TempDir(), resumeGOOS: goos}, "",
				"-v", "--repo", "owner/repo", "execute", "--merge-method", "squash", "--admin", "--show-timing", "--post-merge-delay", "1ms")
			if !errors.Is(run.err, executor.ErrExecutionFailed) {
				t.Fatalf("error = %v, want ErrExecutionFailed", run.err)
			}
			_, afterPrefix, found := strings.Cut(run.stdout, "To continue")
			if !found {
				t.Fatalf("stdout has no resume hint:\n%s", run.stdout)
			}
			hint, _, _ := strings.Cut(afterPrefix, "\n")

			// The hinted command runs through a fresh root command. The dry run keeps it off GitHub,
			// and the flags it parses must match the interrupted run's.
			root := newRootCommand(commandDeps{lister: planFileFixture(), operator: githubtest.New()})
			stdout := &bytes.Buffer{}
			root.SetOut(stdout)
			root.SetErr(&bytes.Buffer{})
			root.SetArgs(append(hintArgs(t, "To continue"+hint, goos), "--dry-run"))
			if err := root.Execute(); err != nil {
				t.Fatalf("hinted command %q failed: %v\n%s", hint, err, stdout.String())
			}
			if !strings.Contains(stdout.String(), "Dry run: 2 PR(s) would be processed in this order:") {
				t.Fatalf("hinted command %q did not run the resume plan:\n%s", hint, stdout.String())
			}

			execute, _, err := root.Find([]string{"execute"})
			if err != nil {
				t.Fatalf("Find(execute) error = %v", err)
			}
			for name, want := range map[string]string{"merge-method": "squash", "admin": "true", "show-timing": "true", "post-merge-delay": "1ms"} {
				if got := execute.Flags().Lookup(name).Value.String(); got != want {
					t.Errorf("execute --%s = %q, want %q from the interrupted run", name, got, want)
				}
			}
			if got := root.PersistentFlags().Lookup("verbose").Value.String(); got != "1" {
				t.Errorf("--verbose = %q, want 1 from the interrupted run", got)
			}
		})
	}
}

// hintArgs splits the command of a resume hint into arguments the way the shell named by goos
// does. It understands only the quoting shellQuote produces.
func hintArgs(t *testing.T, hint, goos string) []string {
	t.Helper()

	_, command, found := strings.Cut(hint, "depflow ")
	if !found {
		t.Fatalf("hint has no depflow command: %q", hint)
	}
	var args []string
	var arg strings.Builder
	inArg, quoted := false, false
	for i := 0; i < len(command); i++ {
		c := command[i]
		switch {
		case quoted && c == '\'' && goos == "windows" && i+1 < len(command) && command[i+1] == '\'':
			arg.WriteByte('\'')
			i++
		case quoted && c == '\'':
			quoted = false
		case quoted:
			arg.WriteByte(c)
		case c == '\'':
			quoted, inArg = true, true
		case c == ' ':
			if inArg {
				args = append(args, arg.String())
				arg.Reset()
				inArg = false
			}
		case c == '\\' && goos != "windows" && i+1 < len(command):
			i++
			arg.WriteByte(command[i])
			inArg = true
		default:
			arg.WriteByte(c)
			inArg = true
		}
	}
	if inArg {
		args = append(args, arg.String())
	}
	return args
}
