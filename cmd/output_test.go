package cmd

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
	"github.com/JakeTRogers/depflow/v3/internal/executor"
	"github.com/JakeTRogers/depflow/v3/internal/githubcli"
	"github.com/JakeTRogers/depflow/v3/internal/githubtest"
	"github.com/JakeTRogers/depflow/v3/internal/planfile"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
)

func TestSanitizeStripsTerminalControlBytes(t *testing.T) {
	t.Parallel()

	input := "safe\x00\x1b]8;;https://example.test\x07link\x1b]8;;\x07\tline\nnext\rend\x7f"
	got := sanitize(input)
	want := "safe]8;;https://example.testlink]8;;\tline\nnext\rend"
	if got != want {
		t.Fatalf("sanitize() = %q, want %q", got, want)
	}
}

func TestWriteScannedPRSanitizesGitHubFields(t *testing.T) {
	t.Parallel()

	pr := dependabot.PR{
		Number:  42,
		Title:   "Bump \x1b[31mlodash\x07",
		URL:     "https://example.test/pr/42\x1b]8;;evil\x07",
		Author:  "dependabot[bot]\x1b[0m",
		BaseRef: "main\x7f",
		HeadRef: "dependabot/npm_and_yarn/lodash-4.17.21\x1b[31m",
		Labels:  []string{"dependencies\x1b[0m", "security\x07"},
		Classification: dependabot.Classification{
			DependencyName:   "lodash\x1b[0m",
			Ecosystem:        "npm-and-yarn\x07",
			ChangeKind:       dependabot.ChangePatch,
			DependencyType:   dependabot.DependencyType("development\x1b[0m"),
			DeveloperTooling: true,
		},
	}

	var output bytes.Buffer
	if err := writeScannedPR(&output, pr); err != nil {
		t.Fatalf("writeScannedPR() error = %v", err)
	}

	got := output.String()
	if strings.ContainsAny(got, "\x00\x07\x1b\x7f") {
		t.Fatalf("scan output contains terminal control bytes: %q", got)
	}
	if !strings.Contains(got, "#42 Bump [31mlodash") {
		t.Fatalf("scan output = %q, want sanitized title", got)
	}
	if !strings.Contains(got, "dependency: lodash[0m") {
		t.Fatalf("scan output = %q, want sanitized dependency", got)
	}
	if !strings.Contains(got, "labels: dependencies[0m, security") {
		t.Fatalf("scan output = %q, want sanitized labels", got)
	}
	if !strings.Contains(got, "url: https://example.test/pr/42]8;;evil") {
		t.Fatalf("scan output = %q, want sanitized url", got)
	}
}

func TestWriteCompactPlan(t *testing.T) {
	t.Parallel()

	longDependency := strings.Repeat("long-dependency-", 20)
	tests := []struct {
		name string
		plan planner.Plan
		want string
	}{
		{name: "empty"},
		{
			name: "order and effective grouped change",
			plan: planner.Plan{Items: []planner.PlannedPR{
				{PR: dependabot.PR{Number: 7, Classification: dependabot.Classification{
					Ecosystem: "npm-and-yarn", DependencyName: "frontend group", ContainsMajorUpdate: true,
					ReleaseImpact: dependabot.ReleaseNonReleasing,
				}}, Bucket: planner.BucketMajor},
				{PR: dependabot.PR{Number: 3, Classification: dependabot.Classification{
					Ecosystem: "go-modules", DependencyName: "github.com/pkg/errors", ChangeKind: dependabot.ChangePatch,
					ReleaseImpact: dependabot.ReleaseReleasing,
				}}, Bucket: planner.BucketPatch},
			}},
			want: "ORDER PR BUCKET ECOSYSTEM DEPENDENCY CHANGE RELEASE\n1 #7 major npm-and-yarn frontend group major non-releasing\n2 #3 patch go-modules github.com/pkg/errors patch releasing\n",
		},
		{
			name: "sanitize whitespace and preserve long identifiers",
			plan: planner.Plan{Items: []planner.PlannedPR{
				{PR: dependabot.PR{Number: 2, Classification: dependabot.Classification{
					Ecosystem: "npm-and-yarn\x07", DependencyName: longDependency + "\x1b\n\t\rname", ChangeKind: dependabot.ChangeMinor,
				}}, Bucket: planner.BucketMinor},
				{PR: dependabot.PR{Number: 1, Title: "Fallback\n\ttitle\r\x07"}, Bucket: planner.BucketUnknown},
				{PR: dependabot.PR{Number: 4}, Bucket: planner.BucketUnknown},
			}},
			want: "ORDER PR BUCKET ECOSYSTEM DEPENDENCY CHANGE RELEASE\n1 #2 minor npm-and-yarn " + longDependency + " name minor unknown\n2 #1 unknown unknown Fallback title unknown unknown\n3 #4 unknown unknown unknown unknown unknown\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var output bytes.Buffer
			if err := writeCompactPlan(&output, test.plan); err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(output.String(), "\n")
			for index, line := range lines {
				lines[index] = strings.Join(strings.Fields(line), " ")
			}
			if got := strings.Join(lines, "\n"); got != test.want {
				t.Fatalf("output = %q, want %q", got, test.want)
			}
		})
	}
}

func TestWritePlanItemsPropagatesWriteErrors(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name    string
		details bool
	}{
		{name: "compact"},
		{name: "details", details: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			reader, writer := io.Pipe()
			t.Cleanup(func() { _ = writer.Close() })
			want := errors.New("output unavailable")
			if err := reader.CloseWithError(want); err != nil {
				t.Fatal(err)
			}
			plan := planner.Plan{Items: []planner.PlannedPR{{PR: dependabot.PR{Number: 1}}}}
			if err := writePlanItems(writer, plan, test.details); !errors.Is(err, want) {
				t.Fatalf("error = %v, want %v", err, want)
			}
		})
	}
}

func TestWritePlannedPRSanitizesGitHubFields(t *testing.T) {
	t.Parallel()

	item := planner.PlannedPR{
		PR: dependabot.PR{
			Number: 7,
			Title:  "Bump \x1b[31mgithub.com/pkg/errors\x07",
			URL:    "https://example.test/pr/7\x1b]8;;evil\x07",
			Classification: dependabot.Classification{
				DependencyName: "github.com/pkg/errors\x1b[0m",
				Ecosystem:      "go-modules\x07",
				ChangeKind:     dependabot.ChangeMinor,
			},
		},
		Bucket: planner.BucketMinor,
		Reason: "minor update from 0.8.1 to 0.9.1\x1b[0m",
	}

	var output bytes.Buffer
	if err := writePlannedPR(&output, 1, item); err != nil {
		t.Fatalf("writePlannedPR() error = %v", err)
	}

	got := output.String()
	if strings.ContainsAny(got, "\x00\x07\x1b\x7f") {
		t.Fatalf("plan output contains terminal control bytes: %q", got)
	}
	if !strings.Contains(got, "1. #7 [minor] Bump [31mgithub.com/pkg/errors") {
		t.Fatalf("plan output = %q, want sanitized title", got)
	}
	if !strings.Contains(got, "dependency: github.com/pkg/errors[0m") {
		t.Fatalf("plan output = %q, want sanitized dependency", got)
	}
	if !strings.Contains(got, "reason: minor update from 0.8.1 to 0.9.1[0m") {
		t.Fatalf("plan output = %q, want sanitized reason", got)
	}
	if !strings.Contains(got, "url: https://example.test/pr/7]8;;evil") {
		t.Fatalf("plan output = %q, want sanitized url", got)
	}
}

func TestWriteExcludedPRsSanitizesTitlesAndReasons(t *testing.T) {
	t.Parallel()

	excluded := []dependabot.ExcludedPR{{
		PR: dependabot.PR{
			Number: 8,
			Title:  "Bump \x1b[31mnext\x07 from 14.2.0 to 15.0.0",
		},
		Reason: "change-kind \x1b[31m\"major\"\x07 not in --change-kind allow-list",
	}}

	var output bytes.Buffer
	if err := writeExcludedPRs(&output, "Excluded by filters", excluded); err != nil {
		t.Fatalf("writeExcludedPRs() error = %v", err)
	}

	got := output.String()
	if strings.ContainsAny(got, "\x00\x07\x1b\x7f") {
		t.Fatalf("excluded output contains terminal control bytes: %q", got)
	}
	if !strings.Contains(got, "Excluded by filters (1):") {
		t.Fatalf("excluded output = %q, want heading", got)
	}
	if !strings.Contains(got, "#8 Bump [31mnext from 14.2.0 to 15.0.0") {
		t.Fatalf("excluded output = %q, want sanitized title", got)
	}
	if !strings.Contains(got, `change-kind [31m"major" not in --change-kind allow-list`) {
		t.Fatalf("excluded output = %q, want sanitized reason", got)
	}
}

func TestPrintDryRunAndResultSanitizeTitlesAndErrors(t *testing.T) {
	t.Parallel()

	plan := planner.Plan{Items: []planner.PlannedPR{{
		PR: dependabot.PR{
			Number: 5,
			Title:  "Bump \x1b[31mactions/cache\x07",
		},
		Bucket: planner.BucketCI,
		Reason: "GitHub Actions ecosystem update sorts first\x1b[0m",
	}}}

	var dryRunOutput bytes.Buffer
	if err := printDryRun(&dryRunOutput, plan); err != nil {
		t.Fatalf("printDryRun() error = %v", err)
	}
	if strings.ContainsAny(dryRunOutput.String(), "\x00\x07\x1b\x7f") {
		t.Fatalf("dry-run output contains terminal control bytes: %q", dryRunOutput.String())
	}

	result := &executor.Result{Processed: []executor.PRResult{{
		Item:  planner.PlannedPR{PR: dependabot.PR{Number: 5, Title: "Bump \x1b[31mactions/cache\x07"}},
		Error: errors.New("merge failed at https://example.test/pr/5\x1b]8;;evil\x07"),
	}}}

	var resultOutput bytes.Buffer
	if err := printResult(&resultOutput, result, nil, false); err != nil {
		t.Fatalf("printResult() error = %v", err)
	}

	got := resultOutput.String()
	if strings.ContainsAny(got, "\x00\x07\x1b\x7f") {
		t.Fatalf("result output contains terminal control bytes: %q", got)
	}
	if !strings.Contains(got, "#5 Bump [31mactions/cache") {
		t.Fatalf("result output = %q, want sanitized title", got)
	}
	if !strings.Contains(got, "merge failed at https://example.test/pr/5]8;;evil") {
		t.Fatalf("result output = %q, want sanitized error", got)
	}
}

func TestPrintResultShowTimingIncludesDuration(t *testing.T) {
	t.Parallel()

	result := &executor.Result{Processed: []executor.PRResult{{
		Item:     planner.PlannedPR{PR: dependabot.PR{Number: 9, Title: "Bump foo"}},
		Outcome:  executor.OutcomeMerged,
		Duration: 90 * time.Second,
	}}}

	var withTiming bytes.Buffer
	if err := printResult(&withTiming, result, nil, true); err != nil {
		t.Fatalf("printResult() error = %v", err)
	}
	if !strings.Contains(withTiming.String(), "(1m30s)") {
		t.Fatalf("result output = %q, want duration", withTiming.String())
	}

	var withoutTiming bytes.Buffer
	if err := printResult(&withoutTiming, result, nil, false); err != nil {
		t.Fatalf("printResult() error = %v", err)
	}
	if strings.Contains(withoutTiming.String(), "1m30s") {
		t.Fatalf("result output = %q, want no duration when --show-timing is unset", withoutTiming.String())
	}
}

// axiosAlert is an alert that marks #11 (axios, minor) in planFileFixture as a high-severity
// security update.
var axiosAlert = githubcli.DependabotAlert{Ecosystem: "npm", Package: "axios", Severity: "high"}

func TestSecuritySignalInOutputs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		alerts     []githubcli.DependabotAlert
		args       []string
		wantStdout []string
		wantAbsent []string
	}{
		{
			name:       "compact table shows SECURITY column",
			alerts:     []githubcli.DependabotAlert{axiosAlert},
			args:       []string{"plan"},
			wantStdout: []string{"CHANGE  RELEASE  SECURITY\n", "#11  minor   npm-and-yarn    axios             minor   unknown  high\n", "#10  patch   npm-and-yarn    lodash            patch   unknown  -\n"},
		},
		{
			name:       "no SECURITY column without security updates",
			args:       []string{"plan"},
			wantAbsent: []string{"SECURITY"},
		},
		{
			name:       "details show signal and reason",
			alerts:     []githubcli.DependabotAlert{axiosAlert},
			args:       []string{"plan", "--details"},
			wantStdout: []string{"dev-tooling=no security=high\n", "reason: minor update from 1.6.0 to 1.7.0; fixes a high-severity Dependabot alert\n", "dev-tooling=no security=no\n"},
		},
		{
			name:       "security-only filters to security updates",
			alerts:     []githubcli.DependabotAlert{axiosAlert},
			args:       []string{"plan", "--security-only"},
			wantStdout: []string{"Planned order for 1 Dependabot pull request(s)", "#11", "#10 Bump lodash from 4.17.20 to 4.17.21 — not a security update (--security-only)"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			fake := fakeGitHub(planFileFixture())
			for _, alert := range test.alerts {
				fake.AddAlert(alert)
			}
			run := runWithDeps(t, commandDeps{lister: fake}, "", append([]string{"--repo", "owner/repo"}, test.args...)...)
			if run.err != nil {
				t.Fatalf("Execute() error = %v", run.err)
			}
			for _, fragment := range test.wantStdout {
				if !strings.Contains(run.stdout, fragment) {
					t.Fatalf("stdout missing %q:\n%s", fragment, run.stdout)
				}
			}
			for _, fragment := range test.wantAbsent {
				if strings.Contains(run.stdout+run.stderr, fragment) {
					t.Fatalf("output should not contain %q:\n%s%s", fragment, run.stdout, run.stderr)
				}
			}
			if repos := callRepos(fake, githubtest.OpListAlerts); !reflect.DeepEqual(repos, []string{"github.com/owner/repo"}) {
				t.Fatalf("alert lookups = %v, want one for github.com/owner/repo", repos)
			}
		})
	}
}

func TestPlanFileNotesSecurityUpdates(t *testing.T) {
	t.Parallel()

	fake := fakeGitHub(planFileFixture())
	fake.AddAlert(axiosAlert)
	run := runWithDeps(t, commandDeps{lister: fake}, "", "--repo", "owner/repo", "plan", "-o", "-")
	if run.err != nil {
		t.Fatalf("Execute() error = %v", run.err)
	}
	if !strings.Contains(run.stdout, "pick #11 [minor] Bump axios from 1.6.0 to 1.7.0  # security: high\n") {
		t.Fatalf("plan file missing security note:\n%s", run.stdout)
	}
	if _, err := planfile.Parse(strings.NewReader(run.stdout)); err != nil {
		t.Fatalf("plan file with security notes does not parse: %v", err)
	}
}
