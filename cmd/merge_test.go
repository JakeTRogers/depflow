// Merge preference tests exercise the same entry points used by shell commands.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/config"
	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
	"github.com/JakeTRogers/depflow/v3/internal/merge"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

func TestExecuteMergePreferences(t *testing.T) {
	t.Setenv("DEPFLOW_MERGE_METHOD", "rebase")
	for _, test := range []struct {
		name, env, override, want, source string
		repoPreference                    bool
	}{
		{"global", "", "", "squash", "global preference", false},
		{"repository", "", "", "rebase", "repository preference", true},
		{"environment", "merge", "", "merge", "DEPFLOW_MERGE_METHOD", true},
		{"flag", "merge", "squash", "squash", "--merge-method", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.env == "" {
				if err := os.Unsetenv("DEPFLOW_MERGE_METHOD"); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv("DEPFLOW_MERGE_METHOD", test.env)
			}
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := config.Update(path, func(document *config.Document) error {
				if err := document.Set(repo.Repository{}, config.MergeMethod, "squash"); err != nil {
					return err
				}
				if test.repoPreference {
					return document.Set(repo.MustParse("git.example.com/acme/tool", ""), config.MergeMethod, "rebase")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			for _, mode := range []string{"normal", "plan", "edit"} {
				t.Run(mode, func(t *testing.T) {
					lister := &fakeLister{pullRequests: []githubcli.PullRequest{dependabotPullRequest(42, "Bump foo from 1.0.0 to 1.0.1", "dependabot/go_modules/foo-1.0.1", false)}}
					operator := fakeGitHub(lister)
					args := []string{"-v", "--config", path, "--repo", "git.example.com/acme/tool", "execute"}
					if test.override != "" {
						args = append(args, "--merge-method", test.override)
					}
					if mode == "plan" {
						args = append(args, "--plan", writeTestPlan(t, "repo git.example.com/acme/tool", "pick #42"))
					}
					if mode == "edit" {
						args = append(args, "--edit")
					}
					run := runWithDeps(t, commandDeps{lister: lister, operator: operator, editor: &fakeEditor{}}, "", args...)
					if run.err != nil {
						t.Fatal(run.err)
					}
					if opening := "🔄 Merging 1 Dependabot PR in git.example.com/acme/tool (merge method: " + test.want + ")\n"; !strings.HasPrefix(run.stderr, opening) {
						t.Errorf("stderr = %s, want it to start with %s", run.stderr, opening)
					}
					merges := operator.Calls(githubtest.OpMerge)
					if len(merges) != 1 || merges[0].Method.String() != test.want || !strings.Contains(run.stderr, test.source) {
						t.Fatalf("merges=%+v, stderr=%s", merges, run.stderr)
					}
				})
			}
		})
	}
}

func TestMergePreflightFailures(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Update(path, func(document *config.Document) error {
		return document.Set(repo.Repository{}, config.MergeMethod, "merge")
	}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name                     string
		caps                     *githubcli.MergeCapabilities
		capabilityErr, policyErr error
		want                     string
		dryOK                    bool
	}{
		{"disabled", &githubcli.MergeCapabilities{Repo: repo.MustParse("owner/repo", repo.DefaultHost), Methods: []merge.Method{merge.MustParseMethod("squash")}}, nil, nil, "--merge-method squash", false},
		{"none", &githubcli.MergeCapabilities{Repo: repo.MustParse("owner/repo", repo.DefaultHost)}, nil, nil, "methods: none", false},
		{"lookup", nil, errors.New("offline"), nil, "offline", true},
		{"queue", nil, nil, githubcli.ErrMergeQueueUnsupported, "queue-managed", false},
		{"policy lookup", nil, nil, errors.New("permission denied"), "permission denied", true},
		{"cancellation", nil, context.Canceled, nil, "context canceled", false},
	} {
		for _, dry := range []bool{false, true} {
			for _, mode := range []string{"normal", "plan", "edit"} {
				operator := githubtest.New()
				if test.caps != nil {
					operator.SetCapabilities(*test.caps)
				}
				operator.Fail(githubtest.OpReadCapabilities, 0, test.capabilityErr)
				operator.Fail(githubtest.OpCheckMergeAllowed, 0, test.policyErr)
				lister := &fakeLister{pullRequests: []githubcli.PullRequest{dependabotPullRequest(42, "Bump foo from 1.0.0 to 1.0.1", "dependabot/go_modules/foo-1.0.1", false)}}
				args := []string{"--config", path, "--repo", "owner/repo", "execute"}
				if dry {
					args = append(args, "--dry-run")
				}
				if mode == "plan" {
					args = append(args, "--plan", writeTestPlan(t, "repo owner/repo", "pick #42"))
				}
				if mode == "edit" {
					args = append(args, "--edit")
				}
				run := runWithDeps(t, commandDeps{lister: lister, operator: operator, editor: &fakeEditor{}}, "", args...)
				if (run.err == nil) != (dry && test.dryOK) {
					t.Fatalf("%s dry=%v mode=%s: %v", test.name, dry, mode, run.err)
				}
				text := run.stderr
				if run.err != nil {
					text += run.err.Error()
				}
				if !strings.Contains(text, test.want) {
					t.Fatalf("%s: %s", test.name, text)
				}
				assertOperatorUnused(t, operator)
			}
		}
	}
}

func TestMergePreflightContinuesAfterUnverifiedDryRunPolicy(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Update(path, func(document *config.Document) error {
		return document.Set(repo.Repository{}, config.MergeMethod, "merge")
	}); err != nil {
		t.Fatal(err)
	}
	conflict := &githubcli.MethodNotAllowedError{
		Method:       merge.MustParseMethod("merge"),
		Capabilities: githubcli.MergeCapabilities{Repo: repo.MustParse("owner/repo", repo.DefaultHost), Methods: []merge.Method{merge.MustParseMethod("squash")}},
	}
	for _, test := range []struct {
		name               string
		policyErr, wantErr error
		warnings           int
	}{
		{"allowed", nil, nil, 1},
		{"unverified", errors.New("second lookup failed"), nil, 2},
		{"disabled", conflict, conflict, 1},
		{"queue", githubcli.ErrMergeQueueUnsupported, githubcli.ErrMergeQueueUnsupported, 1},
		{"cancellation", context.Canceled, context.Canceled, 1},
	} {
		for _, mode := range []string{"normal", "plan", "edit"} {
			t.Run(test.name+"/"+mode, func(t *testing.T) {
				t.Parallel()
				operator := githubtest.New()
				operator.Fail(githubtest.OpCheckMergeAllowed, 42, errors.New("first lookup failed"))
				operator.Fail(githubtest.OpCheckMergeAllowed, 43, test.policyErr)
				lister := &fakeLister{pullRequests: []githubcli.PullRequest{
					dependabotPullRequest(42, "Bump foo from 1.0.0 to 1.0.1", "dependabot/go_modules/foo-1.0.1", false),
					dependabotPullRequest(43, "Bump foo from 1.0.0 to 1.0.1", "dependabot/go_modules/foo-1.0.1", false),
				}}
				args := []string{"--config", path, "--repo", "owner/repo", "execute", "--dry-run", "--merge-method", "merge"}
				if mode == "plan" {
					args = append(args, "--plan", writeTestPlan(t, "repo owner/repo", "pick #42", "pick #43"))
				}
				if mode == "edit" {
					args = append(args, "--edit")
				}
				run := runWithDeps(t, commandDeps{lister: lister, operator: operator, editor: &fakeEditor{}}, "", args...)
				if checked := fmt.Sprint(operator.Calls(githubtest.OpCheckMergeAllowed)); checked != "[check-merge-allowed #42 check-merge-allowed #43]" {
					t.Fatalf("policy checks = %s, want #42 then #43", checked)
				}
				if !errors.Is(run.err, test.wantErr) {
					t.Fatalf("error = %v, want %v", run.err, test.wantErr)
				}
				if warnings := strings.Count(run.stderr, "Warning: merge policy unverified:"); warnings != test.warnings {
					t.Fatalf("warning count = %d, want %d; stderr = %s", warnings, test.warnings, run.stderr)
				}
				if !strings.Contains(run.stderr, "first lookup failed") {
					t.Fatalf("stderr = %s, want first lookup warning", run.stderr)
				}
				assertOperatorUnused(t, operator)
			})
		}
	}
}

// TestMergePreflightOutput pins what the merge preflight prints with -v, and that the default
// leaves out the details, which are the indented lines.
func TestMergePreflightOutput(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Update(path, func(document *config.Document) error {
		return document.Set(repo.Repository{}, config.MergeMethod, "merge")
	}); err != nil {
		t.Fatal(err)
	}
	const (
		method   = "🔵 Merge method: merge (global preference)\n"
		source   = "  Merge method: merge (global preference)\n"
		enabled  = "  Repository-enabled methods: merge, squash, rebase (branch rules still apply)\n"
		modified = "; no pull requests were modified"
	)
	ownerRepo := repo.MustParse("owner/repo", repo.DefaultHost)
	for _, test := range []struct {
		name       string
		dryRun     bool
		setup      func(*githubtest.GitHub)
		wantStderr string
		wantErr    string
	}{
		{"allowed", true, func(*githubtest.GitHub) {}, method + enabled, ""},
		{"disabled", true, func(fake *githubtest.GitHub) {
			fake.SetCapabilities(githubcli.MergeCapabilities{Repo: ownerRepo, Methods: []merge.Method{merge.MustParseMethod("squash"), merge.MustParseMethod("rebase")}})
		}, method, `global preference: merge method "merge" is disabled for github.com/owner/repo; repository-enabled methods: squash, rebase` + modified +
			"; rerun the same command with --merge-method squash, preserving its filters and plan arguments"},
		{"capability read", false, func(fake *githubtest.GitHub) {
			fake.Fail(githubtest.OpReadCapabilities, 0, errors.New("offline"))
		}, source, "global preference: offline" + modified},
		{"capability read cancelled", true, func(fake *githubtest.GitHub) {
			fake.Fail(githubtest.OpReadCapabilities, 0, context.Canceled)
		}, method, "global preference: context canceled" + modified},
		{"unverified capability read", true, func(fake *githubtest.GitHub) {
			fake.Fail(githubtest.OpReadCapabilities, 0, errors.New("offline"))
		}, method + "⚠️ Warning: merge policy unverified; repository preferences may be unresolved: offline\n", ""},
		{"policy lookup", false, func(fake *githubtest.GitHub) {
			fake.Fail(githubtest.OpCheckMergeAllowed, 42, errors.New("permission denied"))
		}, source + enabled, "global preference: permission denied" + modified},
		{"policy lookup cancelled", true, func(fake *githubtest.GitHub) {
			fake.Fail(githubtest.OpCheckMergeAllowed, 43, context.Canceled)
		}, method + enabled, "global preference: context canceled" + modified},
		{"unverified policy lookups", true, func(fake *githubtest.GitHub) {
			fake.Fail(githubtest.OpCheckMergeAllowed, 42, errors.New("permission denied"))
			fake.Fail(githubtest.OpCheckMergeAllowed, 43, errors.New("rate limited\x1b[2J"))
		}, method + enabled + "⚠️ Warning: merge policy unverified: permission denied\n⚠️ Warning: merge policy unverified: rate limited[2J\n", ""},
		{"queue", true, func(fake *githubtest.GitHub) {
			fake.Fail(githubtest.OpCheckMergeAllowed, 43, fmt.Errorf("PR #43 targets a merge-queue-enabled branch: %w", githubcli.ErrMergeQueueUnsupported))
		}, method + enabled, "global preference: PR #43 targets a merge-queue-enabled branch: " + githubcli.ErrMergeQueueUnsupported.Error() + modified},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			operator := githubtest.New()
			test.setup(operator)
			lister := &fakeLister{pullRequests: []githubcli.PullRequest{
				dependabotPullRequest(42, "Bump bar from 1.0.0 to 1.0.1", "dependabot/go_modules/bar-1.0.1", false),
				dependabotPullRequest(43, "Bump foo from 1.0.0 to 1.0.1", "dependabot/go_modules/foo-1.0.1", false),
			}}
			args := []string{"--config", path, "--repo", "owner/repo", "execute"}
			if test.dryRun {
				args = append(args, "--dry-run")
			}
			withoutDetails := ""
			for line := range strings.Lines(test.wantStderr) {
				if !strings.HasPrefix(line, "  ") {
					withoutDetails += line
				}
			}
			for _, level := range []struct {
				args       []string
				wantStderr string
			}{
				{args, withoutDetails},
				{append([]string{"-v"}, args...), test.wantStderr},
			} {
				run := runWithDeps(t, commandDeps{lister: lister, operator: operator}, "", level.args...)
				gotErr := ""
				if run.err != nil {
					gotErr = run.err.Error()
				}
				if run.stderr != level.wantStderr || gotErr != test.wantErr {
					t.Errorf("%v: stderr = %q, error = %q\nwant stderr %q, error %q", level.args, run.stderr, gotErr, level.wantStderr, test.wantErr)
				}
			}
			assertOperatorUnused(t, operator)
		})
	}
}

func TestMergeCompletion(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		methods    []merge.Method
		fail, wait bool
		want       []string
	}{
		{"restricted", []merge.Method{merge.MustParseMethod("squash")}, false, false, []string{"squash"}},
		{"none", nil, false, false, nil},
		{"offline", nil, true, false, []string{"merge", "squash", "rebase"}},
		{"timeout", nil, false, true, []string{"merge", "squash", "rebase"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			operator := githubtest.New()
			operator.SetCapabilities(githubcli.MergeCapabilities{Methods: test.methods})
			if test.fail {
				operator.Fail(githubtest.OpReadCapabilities, 0, errors.New("offline"))
			}
			if test.wait {
				operator.Hang(githubtest.OpReadCapabilities)
			}
			run := runWithDeps(t, commandDeps{operator: operator}, "", "__complete", "execute", "--repo", "git.example.com/acme/tool", "--merge-method", "")
			if repos := callRepos(operator, githubtest.OpReadCapabilities); run.err != nil || len(repos) != 1 || repos[0] != "git.example.com/acme/tool" {
				t.Fatalf("%+v repos=%v", run, repos)
			}
			var names []string
			for line := range strings.SplitSeq(run.stdout, "\n") {
				if strings.Contains(line, "\t") {
					names = append(names, strings.SplitN(line, "\t", 2)[0])
				}
			}
			if !reflect.DeepEqual(names, test.want) || !strings.Contains(run.stdout, ":4") || strings.Contains(run.stdout, "offline") {
				t.Fatalf("%q", run.stdout)
			}
		})
	}
}

func TestInvalidMergeFlagBeforeDiscovery(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"bad", ""} {
		lister := &fakeLister{}
		run := runWithDeps(t, commandDeps{lister: lister}, "", "execute", "--merge-method="+value)
		if run.err == nil || len(lister.limits) != 0 {
			t.Fatalf("%s: %+v", value, run)
		}
	}
}
