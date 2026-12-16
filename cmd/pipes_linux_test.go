package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
)

// reportPathVariable names the environment variable that makes TestOnlyARunOutlivesItsOutput run
// depflow instead, and says where to write down how that went.
const reportPathVariable = "DEPFLOW_TEST_REPORT"

// runAsProcess runs depflow with the arguments that follow "--", against an in-memory GitHub. If it
// is still there when the command ends, it writes to reportPath the command's error, the merges,
// and how a subprocess such as gh takes a broken pipe.
func runAsProcess(reportPath string) {
	operator := fakeGitHub(planFileFixture())
	deps := defaultDeps()
	deps.lister, deps.operator = planFileFixture(), operator
	_, args, _ := strings.Cut(strings.Join(os.Args, "\n"), "\n--\n")
	os.Args = append([]string{"depflow"}, strings.Split(args, "\n")...)
	err := execute(deps)
	reportError(deps.printer(os.Stderr), err)

	gh := exec.Command("sh", "-c", "kill -s PIPE $$").Run()
	report := fmt.Sprintf("%v\n%v\n%v", err, operator.Calls(githubtest.OpMerge), gh)
	if err := os.WriteFile(reportPath, []byte(report), 0o600); err != nil {
		panic(err)
	}
	os.Exit(1)
}

// TestOnlyARunOutlivesItsOutput runs depflow as a process of its own, since a write to a closed
// stdout or stderr ends the whole process by default.
func TestOnlyARunOutlivesItsOutput(t *testing.T) {
	if reportPath := os.Getenv(reportPathVariable); reportPath != "" {
		runAsProcess(reportPath)
	}
	t.Parallel()

	const finished = "writing output: write /dev/stdout: broken pipe\n[merge #13 merge #10 merge #11]\nsignal: broken pipe"
	run := []string{"--repo", "owner/repo", "execute", "--post-merge-delay", "1ms"}
	changedPlan := writeTestPlan(t, "repo owner/repo", "pick #99", "pick #13", "pick #10", "pick #11")
	tests := []struct {
		name         string
		args         []string
		closedStderr bool
		// want is what the process writes down, or empty when the broken pipe ends it.
		want string
	}{
		{name: "run without stdout", args: run, want: finished},
		{name: "run without either", args: run, closedStderr: true, want: finished},
		{name: "run of a changed plan file without stdout", args: append(run, "--plan", changedPlan), want: finished},
		{name: "run with an unmatched ecosystem without either", args: append(run, "--ecosystem", "npm-and-yarn,github-actions,foo"), closedStderr: true, want: finished},
		{name: "dry run", args: append(run, "--dry-run")},
		{name: "plan", args: []string{"--repo", "owner/repo", "plan"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			reader, closed, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = closed.Close() }()
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			reportPath := filepath.Join(home, "report")
			var stderr bytes.Buffer
			process := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestOnlyARunOutlivesItsOutput$", "--"}, test.args...)...)
			process.Env = append(os.Environ(), reportPathVariable+"="+reportPath, "HOME="+home, "XDG_CONFIG_HOME="+home, "TMPDIR="+home)
			process.Stdout, process.Stderr = closed, &stderr
			if test.closedStderr {
				process.Stderr = closed
			}

			err = process.Run()
			exit, ok := errors.AsType[*exec.ExitError](err)
			if !ok {
				t.Fatalf("Run() error = %v, want an exit status", err)
			}
			report, _ := os.ReadFile(reportPath)
			if string(report) != test.want {
				t.Errorf("the process wrote down %q, want %q\n%s", report, test.want, stderr.String())
			}
			wait, ok := exit.Sys().(syscall.WaitStatus)
			if !ok || (wait.Signal() == syscall.SIGPIPE) != (test.want == "") {
				t.Errorf("the process ended with %v", exit)
			}
		})
	}
}
