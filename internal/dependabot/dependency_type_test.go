package dependabot

import (
	"reflect"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/internal/githubcli"
)

// Commit messages below are first commits of real Dependabot PRs, trimmed of release-note links.
// Fixtures marked "derived" splice real entries together for cases no real PR showed.
const (
	// JakeTRogers/depflow#38 (go_modules).
	productionCommitMessage = `fix(deps): bump github.com/spf13/pflag from 1.0.10 to 1.1.0

Bumps [github.com/spf13/pflag](https://github.com/spf13/pflag) from 1.0.10 to 1.1.0.

---
updated-dependencies:
- dependency-name: github.com/spf13/pflag
  dependency-version: 1.1.0
  dependency-type: direct:production
  update-type: version-update:semver-minor
...

Signed-off-by: dependabot[bot] <support@github.com>`

	// JakeTRogers/timeBuddy#64 (go_modules).
	indirectCommitMessage = `fix(deps): bump github.com/go-viper/mapstructure/v2 from 2.3.0 to 2.4.0

Bumps [github.com/go-viper/mapstructure/v2](https://github.com/go-viper/mapstructure) from 2.3.0 to 2.4.0.

---
updated-dependencies:
- dependency-name: github.com/go-viper/mapstructure/v2
  dependency-version: 2.4.0
  dependency-type: indirect
...

Signed-off-by: dependabot[bot] <support@github.com>`

	// JakeTRogers/testDependabot#48 (uv): a one-member grouped update.
	developmentCommitMessage = `build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group

Bumps the ci group with 1 update: [ruff](https://github.com/astral-sh/ruff).


Updates ` + "`ruff`" + ` from 0.15.8 to 0.15.9

---
updated-dependencies:
- dependency-name: ruff
  dependency-version: 0.15.9
  dependency-type: direct:development
  update-type: version-update:semver-patch
  dependency-group: ci
...

Signed-off-by: dependabot[bot] <support@github.com>`

	// JakeTRogers/testDependabot#49 (uv).
	groupedDevelopmentCommitMessage = `build(deps-dev): bump the ci group across 1 directory with 2 updates

Bumps the ci group with 2 updates in the / directory: [pytest](https://github.com/pytest-dev/pytest) and [ruff](https://github.com/astral-sh/ruff).


Updates ` + "`pytest`" + ` from 9.0.2 to 9.0.3

Updates ` + "`ruff`" + ` from 0.15.8 to 0.15.9

---
updated-dependencies:
- dependency-name: pytest
  dependency-version: 9.0.3
  dependency-type: direct:development
  update-type: version-update:semver-patch
  dependency-group: ci
- dependency-name: ruff
  dependency-version: 0.15.9
  dependency-type: direct:development
  update-type: version-update:semver-patch
  dependency-group: ci
...

Signed-off-by: dependabot[bot] <support@github.com>`

	// Derived from JakeTRogers/testDependabot#2 and #49: a production and a development entry.
	groupedMixedCommitMessage = `build(deps): bump the packages group with 2 updates

---
updated-dependencies:
- dependency-name: httpx
  dependency-version: 0.28.1
  dependency-type: direct:production
  update-type: version-update:semver-minor
  dependency-group: packages
- dependency-name: pytest
  dependency-version: 9.0.3
  dependency-type: direct:development
  update-type: version-update:semver-patch
  dependency-group: packages
...

Signed-off-by: dependabot[bot] <support@github.com>`

	// JakeTRogers/getRelease#16 (pre_commit): Dependabot quotes YAML values that need it.
	quotedCommitMessage = `ci(hooks): bump https://github.com/golangci/golangci-lint to 1

---
updated-dependencies:
- dependency-name: https://github.com/golangci/golangci-lint
  dependency-version: '1'
  dependency-type: direct:production
...

Signed-off-by: dependabot[bot] <support@github.com>`

	// Derived from JakeTRogers/testDependabot#48: an npm development dependency whose name
	// matches no developer-tooling keyword.
	scopedDevelopmentCommitMessage = `build(deps-dev): bump @aws-sdk/client-s3 from 3.600.0 to 3.601.0

---
updated-dependencies:
- dependency-name: "@aws-sdk/client-s3"
  dependency-version: 3.601.0
  dependency-type: direct:development
  update-type: version-update:semver-minor
...

Signed-off-by: dependabot[bot] <support@github.com>`
)

func normalizeWithCommit(t *testing.T, title, headRef, commitMessage string) Classification {
	t.Helper()

	pr, ok := Normalize(githubcli.PullRequest{
		Number:             1,
		Title:              title,
		HeadRefName:        headRef,
		Author:             githubcli.PullRequestAuthor{Login: "app/dependabot"},
		FirstCommitMessage: commitMessage,
	})
	if !ok {
		t.Fatal("Normalize() ok = false, want true")
	}
	return pr.Classification
}

func TestNormalizeReadsDependencyTypeFromCommitMetadata(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		title         string
		headRef       string
		commitMessage string
		want          DependencyType
	}{
		{
			name:          "single production dependency",
			title:         "fix(deps): bump github.com/spf13/pflag from 1.0.10 to 1.1.0",
			headRef:       "dependabot/go_modules/github.com/spf13/pflag-1.1.0",
			commitMessage: productionCommitMessage,
			want:          DependencyProduction,
		},
		{
			name:          "single development dependency",
			title:         "build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group",
			headRef:       "dependabot/uv/ci-afcc854bc3",
			commitMessage: developmentCommitMessage,
			want:          DependencyDevelopment,
		},
		{
			name:          "indirect dependency",
			title:         "fix(deps): bump github.com/go-viper/mapstructure/v2 from 2.3.0 to 2.4.0",
			headRef:       "dependabot/go_modules/github.com/go-viper/mapstructure/v2-2.4.0",
			commitMessage: indirectCommitMessage,
			want:          DependencyIndirect,
		},
		{
			name:          "grouped all development",
			title:         "build(deps-dev): bump the ci group across 1 directory with 2 updates",
			headRef:       "dependabot/uv/ci-a3a23d4dd4",
			commitMessage: groupedDevelopmentCommitMessage,
			want:          DependencyDevelopment,
		},
		{
			name:          "grouped mixed production and development",
			title:         "build(deps): bump the packages group with 2 updates",
			headRef:       "dependabot/uv/packages-a599cde353",
			commitMessage: groupedMixedCommitMessage,
			want:          DependencyProduction,
		},
		{
			name:          "quoted values",
			title:         "ci(hooks): bump https://github.com/golangci/golangci-lint to 1",
			headRef:       "dependabot/pre_commit/https-/github.com/golangci/golangci-lint-1",
			commitMessage: quotedCommitMessage,
			want:          DependencyProduction,
		},
		{
			name:          "missing commit message",
			title:         "Bump lodash from 4.17.20 to 4.17.21",
			commitMessage: "",
			want:          DependencyUnknown,
		},
		{
			name:          "commit message without metadata",
			title:         "Bump lodash from 4.17.20 to 4.17.21",
			commitMessage: "Bump lodash from 4.17.20 to 4.17.21\n\nSigned-off-by: dependabot[bot] <support@github.com>",
			want:          DependencyUnknown,
		},
		{
			name:          "malformed metadata",
			title:         "Bump lodash from 4.17.20 to 4.17.21",
			commitMessage: "Bump lodash\n\n---\nupdated-dependencies:\n- dependency-name: [lodash\n  dependency-type: direct:development\n...\n",
			want:          DependencyUnknown,
		},
		{
			name:          "unrecognized dependency type",
			title:         "Bump lodash from 4.17.20 to 4.17.21",
			commitMessage: strings.Replace(productionCommitMessage, "direct:production", "direct:optional", 1),
			want:          DependencyUnknown,
		},
		{
			name:          "development entry beside an entry without a type",
			title:         "Bump the ci group with 2 updates",
			commitMessage: strings.Replace(groupedDevelopmentCommitMessage, "  dependency-type: direct:development\n  update-type: version-update:semver-patch\n  dependency-group: ci\n- ", "  update-type: version-update:semver-patch\n  dependency-group: ci\n- ", 1),
			want:          DependencyUnknown,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got := normalizeWithCommit(t, test.title, test.headRef, test.commitMessage)
			if got.DependencyType != test.want {
				t.Fatalf("DependencyType = %q, want %q", got.DependencyType, test.want)
			}
		})
	}
}

func TestNormalizeMarksDeveloperToolingByDependencyTypeOrKeyword(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		title         string
		commitMessage string
		wantTooling   bool
		wantKeywords  []string
	}{
		{
			name:          "development dependency without a keyword",
			title:         "build(deps-dev): bump @aws-sdk/client-s3 from 3.600.0 to 3.601.0",
			commitMessage: scopedDevelopmentCommitMessage,
			wantTooling:   true,
		},
		{
			name:          "development dependency with a keyword",
			title:         "build(deps-dev): bump ruff from 0.15.8 to 0.15.9 in the ci group",
			commitMessage: developmentCommitMessage,
			wantTooling:   true,
			wantKeywords:  []string{"ruff"},
		},
		{
			name:          "production dependency with a keyword",
			title:         "Bump github.com/golangci/golangci-lint from 1.0.0 to 1.0.1",
			commitMessage: strings.ReplaceAll(productionCommitMessage, "github.com/spf13/pflag", "github.com/golangci/golangci-lint"),
			wantTooling:   true,
			wantKeywords:  []string{"golangci-lint"},
		},
		{
			name:         "unknown type with a keyword",
			title:        "Bump github.com/stretchr/testify from 1.9.0 to 1.9.1",
			wantTooling:  true,
			wantKeywords: []string{"testify"},
		},
		{
			name:          "production dependency without a keyword",
			title:         "fix(deps): bump github.com/spf13/pflag from 1.0.10 to 1.1.0",
			commitMessage: productionCommitMessage,
		},
		{
			name:          "indirect dependency without a keyword",
			title:         "fix(deps): bump github.com/go-viper/mapstructure/v2 from 2.3.0 to 2.4.0",
			commitMessage: indirectCommitMessage,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got := normalizeWithCommit(t, test.title, "", test.commitMessage)
			if got.DeveloperTooling != test.wantTooling {
				t.Fatalf("DeveloperTooling = %t, want %t (%+v)", got.DeveloperTooling, test.wantTooling, got)
			}
			if !reflect.DeepEqual(nonNil(got.DevToolingKeywords), nonNil(test.wantKeywords)) {
				t.Fatalf("DevToolingKeywords = %v, want %v", got.DevToolingKeywords, test.wantKeywords)
			}
		})
	}
}

func TestParseDependencyType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input  string
		want   DependencyType
		wantOk bool
	}{
		{input: "production", want: DependencyProduction, wantOk: true},
		{input: " Development ", want: DependencyDevelopment, wantOk: true},
		{input: "INDIRECT", want: DependencyIndirect, wantOk: true},
		{input: "unknown", want: DependencyUnknown, wantOk: true},
		{input: "direct:development", wantOk: false},
		{input: "", wantOk: false},
		{input: "bogus", wantOk: false},
	}

	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			t.Parallel()

			got, ok := ParseDependencyType(test.input)
			if ok != test.wantOk {
				t.Fatalf("ParseDependencyType(%q) ok = %t, want %t", test.input, ok, test.wantOk)
			}
			if ok && got != test.want {
				t.Fatalf("ParseDependencyType(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}
