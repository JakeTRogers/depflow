package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/executor"
	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
)

// transcript runs a command with both its streams going to the same place, and returns what a
// terminal would show: every line in the order it was printed, then the error as main prints it.
// The path of a resume plan reads {{RESUME}}.
func transcript(ctx context.Context, t *testing.T, deps commandDeps, args ...string) string {
	t.Helper()

	deps.resumeDir = t.TempDir()
	deps.resumeGOOS = "linux"
	out := &bytes.Buffer{}
	cmd := newRootCommand(deps)
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs(args)
	if err := cmd.ExecuteContext(ctx); err != nil {
		reportError(deps.printer(out), err)
	}

	text := out.String()
	resumePlans, err := filepath.Glob(filepath.Join(deps.resumeDir, "*"))
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	for _, path := range resumePlans {
		text = strings.ReplaceAll(text, shellQuote(path, deps.resumeGOOS), "{{RESUME}}")
	}
	return text
}

// TestExecutePrints pins everything execute prints. planFileFixture plans #13, #10, #11 and holds
// back #12 (major) and #14 (draft).
func TestExecutePrints(t *testing.T) {
	t.Parallel()

	fail := func(numbers ...int) func(*githubtest.GitHub) {
		return func(fake *githubtest.GitHub) {
			for _, number := range numbers {
				failCI(fake, number)
			}
		}
	}
	failPostMergeCI := func(fake *githubtest.GitHub) {
		fake.SetPostMergeCI("main", githubtest.Run{Name: "CI", Conclusion: "failure"})
	}
	planFile := writeTestPlan(t, "repo owner/repo", "pick #11", "pick #10", "skip #12", "skip #13", "skip #14")

	tests := []struct {
		name  string
		setup func(*githubtest.GitHub)
		// cancelAfter interrupts the command this long after it starts.
		cancelAfter time.Duration
		// args follow --repo owner/repo.
		args []string
		want string
	}{
		{name: "a run", setup: fail(10), args: []string{"execute"}, want: `🔄 Merging 3 Dependabot PRs in owner/repo (merge method: merge)
⚪ Excluded by filters: #12, #14
✅ #13 Bump actions/checkout from 4.1.0 to 4.1.1
🔴 #10 Bump lodash from 4.17.20 to 4.17.21: check "ci" failed

📊 Summary: 1 merged, 1 failed (#10), 1 not attempted (#11)
📝 To continue, run: depflow --repo=owner/repo execute --plan {{RESUME}}
   #10 is listed first. To leave it out, change its line to skip.
🔴 Error: run stopped at PR #10
`},
		{name: "a run with -v", setup: fail(10), args: []string{"-v", "execute"}, want: `🔄 Merging 3 Dependabot PRs in owner/repo (merge method: merge)
  Merge method: merge (built-in default)
  Repository-enabled methods: merge, squash, rebase (branch rules still apply)
  Order:
  1. #13 [ci] Bump actions/checkout from 4.1.0 to 4.1.1
  2. #10 [patch] Bump lodash from 4.17.20 to 4.17.21
  3. #11 [minor] Bump axios from 1.6.0 to 1.7.0
⚪ Excluded by filters: #12, #14
  #12 Bump react from 17.0.2 to 18.0.0 — change-kind "major" not in --change-kind allow-list
  #14 Bump express from 4.18.1 to 4.18.2 — draft PR (use --include-drafts to include)
  #13: checks passed
  #13: merged
  #13: post-merge CI passed
✅ #13 Bump actions/checkout from 4.1.0 to 4.1.1
🔴 #10 Bump lodash from 4.17.20 to 4.17.21: check "ci" failed

📊 Summary: 1 merged, 1 failed (#10), 1 not attempted (#11)
📝 To continue, run: depflow --repo=owner/repo --verbose=1 execute --plan {{RESUME}}
   #10 is listed first. To leave it out, change its line to skip.
🔴 Error: run stopped at PR #10
`},
		{name: "a plan file", args: []string{"execute", "--plan", planFile}, want: `🔄 Merging 2 Dependabot PRs in owner/repo (merge method: merge)
✅ #11 Bump axios from 1.6.0 to 1.7.0
✅ #10 Bump lodash from 4.17.20 to 4.17.21

📊 Summary: 2 merged
`},
		{name: "a plan file with -v", args: []string{"-v", "execute", "--plan", planFile}, want: `🔄 Merging 2 Dependabot PRs in owner/repo (merge method: merge)
  Merge method: merge (built-in default)
  Repository-enabled methods: merge, squash, rebase (branch rules still apply)
  Order:
  1. #11 [minor] Bump axios from 1.6.0 to 1.7.0
  2. #10 [patch] Bump lodash from 4.17.20 to 4.17.21
  #11: checks passed
  #11: merged
  #11: post-merge CI passed
✅ #11 Bump axios from 1.6.0 to 1.7.0
  #10: checks passed
  #10: merged
✅ #10 Bump lodash from 4.17.20 to 4.17.21

📊 Summary: 2 merged
`},
		{name: "a dry run", args: []string{"--limit", "2", "execute", "--dry-run"}, want: `⚪ Excluded by filters: #12, #14
⏳ Not included: 1 more eligible PR(s) beyond --limit 2
🔵 Dry run: 2 PRs would be processed in this order:
1. #13 [ci] Bump actions/checkout from 4.1.0 to 4.1.1
2. #10 [patch] Bump lodash from 4.17.20 to 4.17.21
🔵 Merge method: merge (built-in default)
`},
		{name: "a dry run with -v", args: []string{"-v", "--limit", "2", "execute", "--dry-run"}, want: `⚪ Excluded by filters: #12, #14
  #12 Bump react from 17.0.2 to 18.0.0 — change-kind "major" not in --change-kind allow-list
  #14 Bump express from 4.18.1 to 4.18.2 — draft PR (use --include-drafts to include)
⏳ Not included: 1 more eligible PR(s) beyond --limit 2
🔵 Dry run: 2 PRs would be processed in this order:
1. #13 [ci] Bump actions/checkout from 4.1.0 to 4.1.1
   reason: GitHub Actions ecosystem update sorts first
2. #10 [patch] Bump lodash from 4.17.20 to 4.17.21
   reason: patch update from 4.17.20 to 4.17.21
🔵 Merge method: merge (built-in default)
  Repository-enabled methods: merge, squash, rebase (branch rules still apply)
`},
		{name: "nothing left to run", args: []string{"--ecosystem", "docker", "execute"}, want: `⚠️ Warning: --ecosystem "docker" matches no open Dependabot PRs (ecosystems found: github-actions, npm-and-yarn)
⚪ Excluded by filters: #10, #11, #12, #13, #14
⚪ Nothing to do after applying filters.
`},
		{name: "every outcome, with their durations", setup: func(fake *githubtest.GitHub) {
			// #13 fails 90s into the run, #10 is closed by then, and #12's post-merge CI, the only one
			// waited for, fails.
			fake.Push(13, "pr-13-failing", []githubtest.Check{{Name: "ci", Conclusion: "failure", After: 90 * time.Second}})
			fake.Close(10)
			failPostMergeCI(fake)
		}, args: []string{"execute", "--change-kind", "all", "--skip-failed", "--show-timing"}, want: `🔄 Merging 4 Dependabot PRs in owner/repo (merge method: merge)
⚪ Excluded by filters: #14
🔴 #13 Bump actions/checkout from 4.1.0 to 4.1.1 (1m30s): check "ci" failed
⚪ #10 Bump lodash from 4.17.20 to 4.17.21 (0s): closed during run
🔴 #11 Bump axios from 1.6.0 to 1.7.0 (10s): merged, but post-merge CI failed: run "CI" failed on branch main

📊 Summary: 0 merged, 1 merged but post-merge CI failed (#11), 1 failed (#13), 1 closed during run (#10), 1 not attempted (#12)
📝 To continue, run: depflow --repo=owner/repo execute --skip-failed --show-timing --plan {{RESUME}}
   #13 is listed first. To leave it out, change its line to skip.
🔴 Error: run stopped at PR #11; 1 PR set aside after failing: #13
`},
		{name: "several PRs set aside", setup: fail(13, 11), args: []string{"execute", "--skip-failed"}, want: `🔄 Merging 3 Dependabot PRs in owner/repo (merge method: merge)
⚪ Excluded by filters: #12, #14
🔴 #13 Bump actions/checkout from 4.1.0 to 4.1.1: check "ci" failed
✅ #10 Bump lodash from 4.17.20 to 4.17.21
🔴 #11 Bump axios from 1.6.0 to 1.7.0: check "ci" failed

📊 Summary: 1 merged, 2 failed (#13, #11)
📝 To continue, run: depflow --repo=owner/repo execute --skip-failed --plan {{RESUME}}
   #13, #11 are listed first. To leave one out, change its line to skip.
🔴 Error: 2 PRs set aside after failing: #13, #11
`},
		{name: "interrupted before a merge", setup: func(fake *githubtest.GitHub) {
			fake.Push(13, "pr-13-slow", []githubtest.Check{{Name: "ci"}})
		}, cancelAfter: time.Minute, args: []string{"execute"}, want: `🔄 Merging 3 Dependabot PRs in owner/repo (merge method: merge)
⚪ Excluded by filters: #12, #14
🔴 #13 Bump actions/checkout from 4.1.0 to 4.1.1: interrupted

📊 Summary: 0 merged, 1 failed (#13), 2 not attempted (#10, #11)
📝 To continue, run: depflow --repo=owner/repo execute --plan {{RESUME}}
   #13 is listed first. To leave it out, change its line to skip.
🔴 Error: run interrupted
`},
		{name: "interrupted while waiting for post-merge CI", setup: func(fake *githubtest.GitHub) {
			fake.SetPostMergeCI("main", githubtest.Run{Name: "CI"})
		}, cancelAfter: time.Minute, args: []string{"execute"}, want: `🔄 Merging 3 Dependabot PRs in owner/repo (merge method: merge)
⚪ Excluded by filters: #12, #14
✅ #13 Bump actions/checkout from 4.1.0 to 4.1.1

📊 Summary: 1 merged, 2 not attempted (#10, #11)
📝 To continue, run: depflow --repo=owner/repo execute --plan {{RESUME}}
🔴 Error: run interrupted
`},
		{name: "a failed preflight", setup: func(fake *githubtest.GitHub) {
			fake.Fail(githubtest.OpCheckMergeAllowed, 10, errors.New("permission denied"))
		}, args: []string{"execute"}, want: "🔴 Error: built-in default: permission denied; no pull requests were modified\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				operator := fakeGitHub(planFileFixture())
				if test.setup != nil {
					test.setup(operator)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if test.cancelAfter != 0 {
					defer time.AfterFunc(test.cancelAfter, cancel).Stop()
				}
				args := append([]string{"--repo", "owner/repo"}, test.args...)
				if got := transcript(ctx, t, commandDeps{lister: planFileFixture(), operator: operator}, args...); got != test.want {
					t.Errorf("printed:\n%s\nwant:\n%s", got, test.want)
				}
			})
		})
	}
}

// TestExecuteColorsEachStreamByItself checks a run's lines on both streams, each of which is in
// color only when it is a terminal itself.
func TestExecuteColorsEachStreamByItself(t *testing.T) {
	t.Parallel()

	const (
		stderr = blue + "🔄 Merging 3 Dependabot PRs in owner/repo (merge method: merge)" + reset + "\n"
		stdout = yellow + "⚪ Excluded by filters: #12, #14" + reset + "\n" +
			green + "✅ #13 Bump actions/checkout from 4.1.0 to 4.1.1" + reset + "\n" +
			red + `🔴 #10 Bump lodash from 4.17.20 to 4.17.21: check "ci" failed` + reset + "\n" +
			"\n" +
			blue + "📊 Summary: 1 merged, 1 failed (#10), 1 not attempted (#11)" + reset + "\n"
	)
	plain := strings.NewReplacer(red, "", green, "", yellow, "", blue, "", reset, "")
	tests := []struct {
		name    string
		on      terminals
		noColor string
		wantOut string
		wantErr string
	}{
		{name: "both are terminals", on: terminals{stdout: true, stderr: true}, wantOut: stdout, wantErr: stderr},
		{name: "stdout is redirected", on: terminals{stderr: true}, wantOut: plain.Replace(stdout), wantErr: stderr},
		{name: "stderr is redirected", on: terminals{stdout: true}, wantOut: stdout, wantErr: plain.Replace(stderr)},
		{name: "NO_COLOR is set", on: terminals{stdout: true, stderr: true}, noColor: "1", wantOut: plain.Replace(stdout), wantErr: plain.Replace(stderr)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				operator := fakeGitHub(planFileFixture())
				failCI(operator, 10)
				deps := commandDeps{lister: planFileFixture(), operator: operator, getenv: func(name string) string {
					return map[string]string{"NO_COLOR": test.noColor}[name]
				}}
				run := runInTerminal(t, deps, test.on, "--repo", "owner/repo", "execute")
				if run.stdout != test.wantOut {
					t.Errorf("stdout = %q\nwant     %q", run.stdout, test.wantOut)
				}
				if run.stderr != test.wantErr {
					t.Errorf("stderr = %q\nwant     %q", run.stderr, test.wantErr)
				}
			})
		})
	}
}

// TestExecuteKeepsControlCharactersFromGitHubOut gives the title of each PR, and a failed check, an
// escape sequence and a line break, and prints as much of them as a run and a dry run do.
func TestExecuteKeepsControlCharactersFromGitHubOut(t *testing.T) {
	t.Parallel()

	const evil = "\x1b[2J\x07\r\nnext"
	colors := strings.NewReplacer(red, "", green, "", yellow, "", blue, "", reset, "")
	for _, args := range [][]string{{"execute"}, {"execute", "--admin"}, {"-v", "execute"}, {"-v", "execute", "--admin"}, {"-v", "execute", "--dry-run"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				lister := planFileFixture()
				for i := range lister.pullRequests {
					lister.pullRequests[i].Title += evil
				}
				operator := fakeGitHub(lister)
				operator.Push(10, "pr-10-failing", []githubtest.Check{{Name: "ci" + evil, Conclusion: "failure"}})
				run := runInTerminal(t, commandDeps{lister: lister, operator: operator}, terminals{stdout: true, stderr: true}, append([]string{"--repo", "owner/repo"}, args...)...)
				for name, stream := range map[string]string{"stdout": run.stdout, "stderr": run.stderr} {
					if text := colors.Replace(stream); strings.ContainsAny(text, "\x1b\x07\r") || strings.Contains(text, "\nnext") {
						t.Errorf("%s has a control character or a line break from GitHub: %q", name, text)
					}
				}
				if want := "#13 Bump actions/checkout from 4.1.0 to 4.1.1[2J next"; !strings.Contains(strings.ReplaceAll(run.stdout, "[ci] ", ""), want) {
					t.Errorf("stdout = %q, want %q in it", run.stdout, want)
				}
			})
		})
	}
}

// writerFunc is a Write method.
type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// TestExecuteReportsOutputItCouldNotWrite checks that the error of a run still says what ended it,
// with what could not be written on a line after that, and that such an error doesn't stop a run.
func TestExecuteReportsOutputItCouldNotWrite(t *testing.T) {
	t.Parallel()

	full := errors.New("no space left on device")
	tests := []struct {
		name      string
		resumeDir string
		stdout    io.Writer
		want      string
	}{
		{name: "results", stdout: writerFunc(func(p []byte) (int, error) {
			if strings.Contains(string(p), "Excluded") {
				return len(p), nil
			}
			return 0, full
		}), want: "🔴 Error: 1 PR set aside after failing: #10\nwriting output: no space left on device\n"},
		{name: "resume plan", resumeDir: "missing", stdout: io.Discard, want: "🔴 Error: 1 PR set aside after failing: #10\ncreating resume plan: open missing"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				operator := fakeGitHub(planFileFixture())
				failCI(operator, 10)
				deps := commandDeps{lister: planFileFixture(), operator: operator, resumeDir: test.resumeDir}
				cmd := newRootCommand(deps)
				cmd.SetOut(test.stdout)
				cmd.SetErr(io.Discard)
				cmd.SetArgs([]string{"--repo", "owner/repo", "execute", "--skip-failed"})
				err := cmd.Execute()
				if !errors.Is(err, executor.ErrExecutionFailed) {
					t.Fatalf("Execute() error = %v, want ErrExecutionFailed", err)
				}
				var reported bytes.Buffer
				reportError(deps.printer(&reported), err)
				if !strings.HasPrefix(reported.String(), test.want) {
					t.Errorf("reported %q, want %q", reported.String(), test.want)
				}
				if merges := operator.Calls(githubtest.OpMerge); len(merges) != 2 {
					t.Errorf("merges = %v, want #13 and #11", merges)
				}
			})
		})
	}
}

// closingPipe is a pipe whose reader closes it after so many reads, each of one write.
type closingPipe struct {
	reads int
	text  bytes.Buffer
}

func (c *closingPipe) Write(p []byte) (int, error) {
	if c.reads == 0 {
		return 0, syscall.EPIPE
	}
	c.reads--
	return c.text.Write(p)
}

// TestExecuteFinishesWhenItsOutputCloses closes what reads the output of a run early, as head does,
// and checks that the run still merges every PR that it can, and what it reports where.
func TestExecuteFinishesWhenItsOutputCloses(t *testing.T) {
	t.Parallel()

	const (
		started = "🔄 Merging 3 Dependabot PRs in owner/repo (merge method: merge)\n"
		broken  = "writing output: broken pipe\n"
		resume  = "📝 To continue, run: depflow --repo=owner/repo execute --plan {{RESUME}}\n   #10 is listed first. To leave it out, change its line to skip.\n"
	)
	changedPlan := writeTestPlan(t, "repo owner/repo", "pick #99", "pick #13 [patch]", "pick #10", "pick #11", "skip #12", "skip #14")
	tests := []struct {
		name string
		args []string
		// reads is how often stdout is read. All of stderr is, unless it goes to the same pipe, as with
		// 2>&1.
		reads      int
		sameStderr bool
		// failing makes the checks of #10 fail, which stops the run before #11.
		failing    bool
		want       string
		wantStderr string
	}{
		{name: "stdout, before a line is read", args: []string{"execute"}, want: "", wantStderr: started + "🔴 Error: " + broken},
		{name: "stdout, after a line", args: []string{"execute"}, reads: 1, want: "⚪ Excluded by filters: #12, #14\n", wantStderr: started + "🔴 Error: " + broken},
		{
			name: "stdout of a run that stops early", args: []string{"execute"}, reads: 1, failing: true,
			want: "⚪ Excluded by filters: #12, #14\n", wantStderr: started + resume + "🔴 Error: run stopped at PR #10\n" + broken,
		},
		{name: "both streams", args: []string{"-v", "execute"}, reads: 1, sameStderr: true, want: started},
		{
			name: "both streams, after the warnings before a run", args: []string{"--ecosystem", "npm-and-yarn,github-actions,foo,bar", "execute"}, reads: 1, sameStderr: true,
			want: "⚠️ Warning: --ecosystem \"foo\" matches no open Dependabot PRs (ecosystems found: github-actions, npm-and-yarn)\n",
		},
		{
			name: "stdout, before what changed since the plan file", args: []string{"execute", "--plan", changedPlan},
			want: "", wantStderr: started + "🔴 Error: " + broken,
		},
		{
			name: "both streams, before the warnings of a run with --edit", args: []string{"--ecosystem", "npm-and-yarn,github-actions,foo", "execute", "--edit"}, sameStderr: true,
			want: "",
		},
		{
			name: "both streams, after what changed since the plan file", args: []string{"execute", "--plan", changedPlan}, reads: 1, sameStderr: true,
			want: "⚠️ Not processed (not an open Dependabot PR): #99\n⚠️ Warning: #13 is now [ci], was [patch] when planned\n",
		},
		{name: "both streams of a run that stops early", args: []string{"-v", "execute"}, reads: 1, sameStderr: true, failing: true, want: started},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				operator := fakeGitHub(planFileFixture())
				wantMerges, wantPlans := "[merge #13 merge #10 merge #11]", 0
				if test.failing {
					failCI(operator, 10)
					wantMerges, wantPlans = "[merge #13]", 1
				}
				stdout, stderr := &closingPipe{reads: test.reads}, &closingPipe{reads: 100}
				if test.sameStderr {
					stderr = stdout
				}
				deps := commandDeps{lister: planFileFixture(), operator: operator, resumeDir: t.TempDir(), resumeGOOS: "linux", editor: &fakeEditor{}}
				cmd := newRootCommand(deps)
				cmd.SetOut(stdout)
				cmd.SetErr(stderr)
				cmd.SetArgs(append([]string{"--repo", "owner/repo"}, test.args...))
				err := cmd.Execute()
				if !errors.Is(err, syscall.EPIPE) || errors.Is(err, executor.ErrExecutionFailed) != test.failing {
					t.Errorf("Execute() error = %v, want the broken pipe, and whether the run failed", err)
				}
				reportError(deps.printer(stderr), err)

				if merges := fmt.Sprint(operator.Calls(githubtest.OpMerge)); merges != wantMerges {
					t.Errorf("merges = %s, want %s", merges, wantMerges)
				}
				plans, err := filepath.Glob(filepath.Join(deps.resumeDir, "*"))
				if err != nil || len(plans) != wantPlans {
					t.Fatalf("resume plans = %v, %v; want %d", plans, err, wantPlans)
				}
				if got := stdout.text.String(); got != test.want {
					t.Errorf("stdout = %q, want %q", got, test.want)
				}
				got := stderr.text.String()
				for _, path := range plans {
					got = strings.ReplaceAll(got, path, "{{RESUME}}")
				}
				if !test.sameStderr && got != test.wantStderr {
					t.Errorf("stderr = %q, want %q", got, test.wantStderr)
				}
			})
		})
	}
}
