package cmd

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
)

// The escape sequences that status lines use, for expected output.
const (
	red    = "\x1b[31m"
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	blue   = "\x1b[34m"
	reset  = "\x1b[0m"
)

// terminals says which of a command's output streams are terminals.
type terminals struct {
	stdout, stderr bool
}

// runInTerminal is runWithDeps with the streams in on as terminals that show color.
func runInTerminal(t *testing.T, deps commandDeps, on terminals, args ...string) commandRun {
	t.Helper()

	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	deps.isTerminal = func(w io.Writer) bool { return w == stdout && on.stdout || w == stderr && on.stderr }
	cmd := newRootCommand(deps)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return commandRun{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

// TestStatusLinesAreColoredOnlyInATerminal checks, on a plan that writes a status line to each
// stream, that each stream is in color only when it is a terminal itself, and that neither is when
// the environment is against it.
func TestStatusLinesAreColoredOnlyInATerminal(t *testing.T) {
	t.Parallel()

	const (
		wrote   = "📝 Wrote plan for 3 PR(s) to {{FILE}} (2 more listed as skip)."
		edit    = "   Edit it, then run: depflow --repo owner/repo execute --plan {{FILE}}"
		warning = `⚠️ Warning: --exclude-ecosystem "npn" matches no open Dependabot PRs (ecosystems found: github-actions, npm-and-yarn)`

		plainOut = wrote + "\n" + edit + "\n"
		plainErr = warning + "\n"
		colorOut = green + wrote + reset + "\n" + green + edit + reset + "\n"
		colorErr = yellow + warning + reset + "\n"
	)
	both := terminals{stdout: true, stderr: true}
	tests := []struct {
		name    string
		on      terminals
		env     map[string]string
		wantOut string
		wantErr string
	}{
		{name: "both are terminals", on: both, wantOut: colorOut, wantErr: colorErr},
		{name: "stdout is redirected", on: terminals{stderr: true}, wantOut: plainOut, wantErr: colorErr},
		{name: "stderr is redirected", on: terminals{stdout: true}, wantOut: colorOut, wantErr: plainErr},
		{name: "both are redirected", wantOut: plainOut, wantErr: plainErr},
		{name: "NO_COLOR is set", on: both, env: map[string]string{"NO_COLOR": "1"}, wantOut: plainOut, wantErr: plainErr},
		{name: "NO_COLOR is empty", on: both, env: map[string]string{"NO_COLOR": ""}, wantOut: colorOut, wantErr: colorErr},
		{name: "TERM is dumb", on: both, env: map[string]string{"TERM": "dumb"}, wantOut: plainOut, wantErr: plainErr},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			file := filepath.Join(t.TempDir(), "plan.txt")
			deps := commandDeps{lister: planFileFixture(), getenv: func(name string) string { return test.env[name] }}
			run := runInTerminal(t, deps, test.on, "--repo", "owner/repo", "--exclude-ecosystem", "npn", "plan", "-o", file)
			if run.err != nil {
				t.Fatalf("Execute() error = %v", run.err)
			}
			if got := strings.ReplaceAll(run.stdout, file, "{{FILE}}"); got != test.wantOut {
				t.Errorf("stdout = %q\nwant     %q", got, test.wantOut)
			}
			if run.stderr != test.wantErr {
				t.Errorf("stderr = %q\nwant     %q", run.stderr, test.wantErr)
			}
		})
	}
}

// TestStatusLinesStartWithTheirMarker covers the status lines that aren't part of a run.
func TestStatusLinesStartWithTheirMarker(t *testing.T) {
	t.Parallel()

	const none = "⚪ No open Dependabot pull requests found.\n"
	// The default filters hold #12 (major) and #14 (draft) back from planFileFixture.
	const leftOver = "⏳ Not included: 2 more eligible PR(s) beyond --limit 1\n"
	config := filepath.Join(t.TempDir(), "config.yaml")
	tests := []struct {
		name   string
		lister *fakeLister
		args   []string
		want   string
	}{
		{name: "scan without PRs", lister: &fakeLister{}, args: []string{"scan"}, want: none},
		{name: "plan without PRs", lister: &fakeLister{}, args: []string{"plan"}, want: none},
		{name: "plan file without PRs", lister: &fakeLister{}, args: []string{"plan", "-o", "plan.txt"}, want: none},
		{name: "execute without PRs", lister: &fakeLister{}, args: []string{"execute"}, want: none},
		{name: "execute --edit without PRs", lister: &fakeLister{}, args: []string{"execute", "--edit"}, want: none},
		{name: "plan file with every PR excluded", lister: planFileFixture(), args: []string{"--ecosystem", "docker", "plan", "-o", "plan.txt"}, want: "⚪ Nothing to do after applying filters.\n"},
		{name: "execute --edit with every PR excluded", lister: planFileFixture(), args: []string{"--ecosystem", "docker", "execute", "--edit"}, want: "⚪ Nothing to do after applying filters.\n"},
		{name: "plan with deferred PRs", lister: planFileFixture(), args: []string{"--limit", "1", "plan"}, want: leftOver},
		{
			name: "plan file without picks", args: []string{"execute", "--plan", writeTestPlan(t, "repo owner/repo", "skip #10")}, lister: planFileFixture(),
			want: "⚪ Left alone: 4 open Dependabot PR(s) not listed in the plan file\n⚪ Nothing to do: plan has no pick lines.\n",
		},
		{
			name: "plan file with changed PRs", args: []string{"execute", "--plan", writeTestPlan(t, "repo owner/repo", "pick #99", "pick #12 [minor]", "pick #11 [patch]", "skip #10", "skip #13", "skip #14"), "--dry-run"}, lister: planFileFixture(),
			want: "⚠️ Not processed (not an open Dependabot PR): #99\n" +
				"⚠️ Not processed: #12 is now [major], was [minor] when planned; change its bucket to [major] in the plan file to include it\n" +
				"⚠️ Warning: #11 is now [minor], was [patch] when planned\n",
		},
		{
			name: "plan file with nothing left to pick", args: []string{"execute", "--plan", writeTestPlan(t, "repo owner/repo", "pick #99", "skip #10", "skip #11", "skip #12", "skip #13", "skip #14")}, lister: planFileFixture(),
			want: "⚠️ Not processed (not an open Dependabot PR): #99\n⚪ Nothing to do: none of the picked PRs can be processed.\n",
		},
		{name: "config set", args: []string{"--config", config, "config", "set", "merge-method", "squash"}, want: "🔧 Set merge-method = squash (github.com/owner/repo)\n"},
		{name: "config reset", args: []string{"--config", filepath.Join(t.TempDir(), "config.yaml"), "config", "reset", "merge-method"}, want: "🔧 Removed saved overrides (github.com/owner/repo); inherited values now apply\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			run := runWithDeps(t, commandDeps{lister: test.lister, operator: githubtest.New()}, "", append([]string{"--repo", "owner/repo"}, test.args...)...)
			if run.err != nil {
				t.Fatalf("Execute() error = %v", run.err)
			}
			if !strings.HasPrefix(run.stdout, test.want) && !strings.HasSuffix(run.stdout, "\n"+test.want) {
				t.Errorf("stdout = %q\nwant it to start or end with %q", run.stdout, test.want)
			}
		})
	}
}

func TestReportError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		terminal bool
		want     string
	}{
		{name: "redirected", err: errors.New("boom"), want: "🔴 Error: boom\n"},
		{name: "terminal", err: errors.New("boom"), terminal: true, want: red + "🔴 Error: boom" + reset + "\n"},
		{name: "several lines have one marker", err: errors.Join(errors.New("boom"), errors.New("bang")), want: "🔴 Error: boom\nbang\n"},
		{name: "line breaks at the end", err: errors.New("unknown command\n\nDid you mean this?\n\tscan\n"), want: "🔴 Error: unknown command\n\nDid you mean this?\n\tscan\n"},
		{name: "control characters", err: errors.New("gh: \x1b[2Jnot found\x07"), terminal: true, want: red + "🔴 Error: gh: [2Jnot found" + reset + "\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var stderr bytes.Buffer
			deps := commandDeps{isTerminal: func(io.Writer) bool { return test.terminal }}
			reportError(deps.printer(&stderr), test.err)
			if stderr.String() != test.want {
				t.Fatalf("reportError() wrote %q, want %q", stderr.String(), test.want)
			}
		})
	}
}
