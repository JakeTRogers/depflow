// Package dependabot normalizes and classifies Dependabot pull requests.
package dependabot

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// ChangeKind describes the semantic version impact inferred from a PR title.
type ChangeKind string

const (
	// ChangeUnknown indicates the semantic version impact could not be inferred.
	ChangeUnknown ChangeKind = "unknown"
	// ChangePatch indicates a patch version change.
	ChangePatch ChangeKind = "patch"
	// ChangeMinor indicates a minor version change.
	ChangeMinor ChangeKind = "minor"
	// ChangeMajor indicates a major version change.
	ChangeMajor ChangeKind = "major"
)

// ReleaseImpact says whether merging a PR calls for a new release, judged from its commit type.
type ReleaseImpact string

const (
	// ReleaseReleasing marks a PR whose commit type is feat, fix, perf or refactor, or that is marked
	// breaking with "!".
	ReleaseReleasing ReleaseImpact = "releasing"
	// ReleaseNonReleasing marks a PR whose commit type is any other type.
	ReleaseNonReleasing ReleaseImpact = "non-releasing"
	// ReleaseUnknown marks a PR whose title has no commit type.
	ReleaseUnknown ReleaseImpact = "unknown"
)

// Classification contains the milestone-1 signals used by the planner.
type Classification struct {
	Ecosystem      string
	DependencyName string
	// Dependencies lists every package the PR updates: the title's dependency, or for a grouped
	// update the packages in Dependabot's update list.
	Dependencies        []string
	PreviousVersion     string
	NextVersion         string
	ChangeKind          ChangeKind
	ContainsMajorUpdate bool
	Grouped             bool
	Security            SecurityStatus
	CI                  bool
	// DependencyType comes from the metadata block of the PR's first commit. A PR that updates
	// several dependencies is development only when all of them are.
	DependencyType DependencyType
	// DeveloperTooling is set for a development dependency or a developer-tooling keyword match.
	DeveloperTooling   bool
	DevToolingKeywords []string
	// CommitType is the lowercase Conventional Commits type that prefixes the PR title, or empty
	// when the title has none.
	CommitType    string
	ReleaseImpact ReleaseImpact
}

var (
	// Requirement updates prefix versions with operators, e.g. "from >=7.4 to >=8.1" or
	// Bundler's "from ~> 6.1 to ~> 7.0", so an operator and the space after it belong to the version.
	fromToPattern                 = regexp.MustCompile(`(?i)\bfrom\s+((?:[<>=~^!]+\s*)?[^\s]+)\s+to\s+((?:[<>=~^!]+\s*)?[^\s]+)\b`)
	bumpTitlePattern              = regexp.MustCompile(`(?i)^bump\s+(.+?)\s+from\b`)
	requirementTitlePattern       = regexp.MustCompile(`(?i)^update\s+(.+?)\s+requirement\s+from\b`)
	groupedDependencyTitlePattern = regexp.MustCompile(`(?i)^bump\s+(.+?)(?:\s+from\s+[^\s]+\s+to\s+[^\s]+)?\s+in\s+(?:the\s+)?(.+?)\s+group\b`)
	groupedSummaryTitlePattern    = regexp.MustCompile(`(?i)^bump\s+(?:the\s+)?(.+?)\s+group\b`)
	conventionalCommitPattern     = regexp.MustCompile(`(?i)^([a-z][a-z0-9-]*)(?:\([^)]*\))*(!)?:\s*`) // group 1: type, group 2: "!"; scopes may repeat: "deps(rust)(deps): "
	versionPattern                = regexp.MustCompile(`(?i)^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?`)
	commitSHAPattern              = regexp.MustCompile(`(?i)^[0-9a-f]{7,40}$`)
	headVersionPattern            = regexp.MustCompile(`-(v?\d+(?:\.\d+){0,2}[^/]*)$`)
	keywordSeparatorPattern       = regexp.MustCompile(`[^a-z0-9]+`)
	// Dependabot lists a group's updates as "Updates `name` from A to B" lines and, for larger
	// groups, a "| Package | From | To |" table whose versions are code spans.
	groupedUpdateLinePattern = regexp.MustCompile("(?im)^updates\\s+`([^`]+)`\\s+from\\s+((?:[<>=~^!]+\\s*)?\\S+)\\s+to\\s+((?:[<>=~^!]+\\s*)?\\S+)")
	groupedUpdateRowPattern  = regexp.MustCompile("(?m)^\\|\\s*(?:\\[([^\\]\\n]+)\\]\\([^)\\n]*\\)|([^|\\n]*?))\\s*\\|\\s*`([^`]+)`\\s*\\|\\s*`([^`]+)`\\s*\\|")

	canonicalDependabotAuthors = map[string]struct{}{
		"app/dependabot":          {},
		"dependabot":              {},
		"dependabot-preview[bot]": {},
		"dependabot[bot]":         {},
	}

	// releasingCommitTypes are the Conventional Commits types that Commitizen's default bump rules
	// release for, besides breaking changes.
	releasingCommitTypes = map[string]bool{
		"feat":     true,
		"fix":      true,
		"perf":     true,
		"refactor": true,
	}

	devToolingKeywords = []string{
		"black",
		"coverage",
		"cypress",
		"eslint",
		"flake8",
		"gofumpt",
		"golangci-lint",
		"goimports",
		"gomock",
		"hadolint",
		"isort",
		"jest",
		"mockery",
		"mypy",
		"playwright",
		"prettier",
		"pytest",
		"rspec",
		"rubocop",
		"ruff",
		"shellcheck",
		"staticcheck",
		"testify",
		"tox",
		"vitest",
	}
)

type semanticVersion struct {
	major int
	minor int
	patch int
}

type groupedTitleMatch struct {
	groupName      string
	leadDependency string
}

// IsAuthor reports whether login is one of the GitHub logins Dependabot opens pull requests as.
func IsAuthor(login string) bool {
	normalized := strings.ToLower(strings.TrimSpace(login))
	if normalized == "" {
		return false
	}

	_, ok := canonicalDependabotAuthors[normalized]
	return ok
}

func (c Classification) HasMajorVersionBump() bool {
	return c.ChangeKind == ChangeMajor || c.ContainsMajorUpdate
}

// IsCommitUpdate reports whether the PR moves between commit SHAs rather than versions.
func (c Classification) IsCommitUpdate() bool {
	return isCommitSHA(c.PreviousVersion) || isCommitSHA(c.NextVersion)
}

// isCommitSHA reports whether value looks like an abbreviated or full git commit SHA. All-digit
// values are treated as versions (for example CalVer), so at least one hex letter is required.
func isCommitSHA(value string) bool {
	value = strings.TrimSpace(value)
	return commitSHAPattern.MatchString(value) && strings.ContainsAny(strings.ToLower(value), "abcdef")
}

// EffectiveChangeKind returns the change kind used for filtering, bucketing, and display.
// Grouped PRs whose body contains a major version bump report as ChangeMajor even when the
// PR's own title has no parseable "from X to Y" version range (ChangeKind would otherwise be
// ChangeUnknown).
func (c Classification) EffectiveChangeKind() ChangeKind {
	if c.HasMajorVersionBump() {
		return ChangeMajor
	}
	return c.ChangeKind
}

// ParseChangeKind parses a case-insensitive --change-kind flag value into a ChangeKind.
func ParseChangeKind(value string) (ChangeKind, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "patch":
		return ChangePatch, true
	case "minor":
		return ChangeMinor, true
	case "major":
		return ChangeMajor, true
	case "unknown":
		return ChangeUnknown, true
	default:
		return "", false
	}
}

func classify(title, body, headRef string, labels []string) Classification {
	ecosystem := inferEcosystem(headRef, title, labels)
	dependencyName := inferDependencyName(title, headRef, ecosystem)
	previousVersion, nextVersion := inferVersionRange(title)
	changeKind := inferChangeKind(previousVersion, nextVersion)
	grouped := inferGrouped(title, headRef, labels)
	containsMajorUpdate := false
	dependencies := []string{dependencyName}
	if grouped {
		containsMajorUpdate = containsGroupedMajorUpdate(body)
		dependencies = groupedDependencies(title, body)
	}
	signalText := dependencySignalText(title)
	devMatches := matchKeywords(signalText, devToolingKeywords)
	commitType, releaseImpact := inferReleaseImpact(title)

	return Classification{
		Ecosystem:           ecosystem,
		DependencyName:      dependencyName,
		Dependencies:        dependencies,
		PreviousVersion:     previousVersion,
		NextVersion:         nextVersion,
		ChangeKind:          changeKind,
		ContainsMajorUpdate: containsMajorUpdate,
		Grouped:             grouped,
		CI:                  ecosystem == "github-actions",
		DependencyType:      DependencyUnknown,
		DeveloperTooling:    len(devMatches) > 0,
		DevToolingKeywords:  devMatches,
		CommitType:          commitType,
		ReleaseImpact:       releaseImpact,
	}
}

// inferReleaseImpact reads the Conventional Commits type from the start of a PR title. The type is
// the leading word, so "deps(rust)(deps):" has type "deps". Types are matched regardless of case.
func inferReleaseImpact(title string) (string, ReleaseImpact) {
	matches := conventionalCommitPattern.FindStringSubmatch(strings.TrimSpace(title))
	if matches == nil {
		return "", ReleaseUnknown
	}

	commitType := strings.ToLower(matches[1])
	breaking := matches[2] == "!"
	switch {
	case breaking:
		return commitType, ReleaseReleasing
	case releasingCommitTypes[commitType]:
		return commitType, ReleaseReleasing
	default:
		return commitType, ReleaseNonReleasing
	}
}

// withDependencyType records the dependency type read from the PR's commit metadata. A
// development dependency is developer tooling whether or not its name matches a keyword.
func (c Classification) withDependencyType(dependencyType DependencyType) Classification {
	c.DependencyType = dependencyType
	c.DeveloperTooling = len(c.DevToolingKeywords) > 0 || dependencyType == DependencyDevelopment
	return c
}

func inferEcosystem(headRef, title string, labels []string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(headRef)), "/")
	if len(parts) >= 2 && parts[0] == "dependabot" && parts[1] != "" {
		return strings.ReplaceAll(parts[1], "_", "-")
	}

	labelText := strings.ToLower(strings.Join(labels, " "))
	if strings.Contains(labelText, "github-actions") || strings.Contains(labelText, "github_actions") {
		return "github-actions"
	}

	titleLower := strings.ToLower(title)
	if strings.Contains(titleLower, "actions/") {
		return "github-actions"
	}

	return ""
}

func inferDependencyName(title, headRef, ecosystem string) string {
	if match, ok := parseGroupedTitle(title); ok {
		return match.displayName()
	}

	if name, ok := singleDependencyName(title); ok {
		return name
	}

	trimmedHeadRef := strings.TrimSpace(headRef)
	if ecosystem == "" {
		return trimmedHeadRef
	}

	rawEcosystem := strings.ReplaceAll(ecosystem, "-", "_")
	prefix := fmt.Sprintf("dependabot/%s/", rawEcosystem)
	remainder := strings.TrimPrefix(trimmedHeadRef, prefix)
	if remainder == trimmedHeadRef {
		return trimmedHeadRef
	}

	return strings.TrimSpace(headVersionPattern.ReplaceAllString(remainder, ""))
}

// singleDependencyName extracts the dependency from "bump X from ..." and
// "update X requirement from ..." titles.
func singleDependencyName(title string) (string, bool) {
	normalizedTitle := stripConventionalCommitPrefix(title)
	for _, pattern := range []*regexp.Regexp{bumpTitlePattern, requirementTitlePattern} {
		if matches := pattern.FindStringSubmatch(normalizedTitle); len(matches) == 2 {
			return strings.TrimSpace(matches[1]), true
		}
	}
	return "", false
}

func inferVersionRange(title string) (string, string) {
	matches := fromToPattern.FindStringSubmatch(strings.TrimSpace(title))
	if len(matches) != 3 {
		return "", ""
	}

	return matches[1], matches[2]
}

func inferGrouped(title, headRef string, labels []string) bool {
	if _, ok := parseGroupedTitle(title); ok {
		return true
	}

	lowerHeadRef := strings.ToLower(headRef)
	if strings.Contains(lowerHeadRef, "/group-") || strings.Contains(lowerHeadRef, "/group_") || strings.Contains(lowerHeadRef, "-group-") {
		return true
	}

	for _, label := range labels {
		lowerLabel := strings.ToLower(label)
		if strings.Contains(lowerLabel, "group") && strings.Contains(lowerLabel, "depend") {
			return true
		}
	}

	return false
}

func parseGroupedTitle(title string) (groupedTitleMatch, bool) {
	trimmedTitle := stripConventionalCommitPrefix(title)
	if matches := groupedDependencyTitlePattern.FindStringSubmatch(trimmedTitle); len(matches) == 3 {
		return groupedTitleMatch{
			groupName:      humanizeGroupName(matches[2]),
			leadDependency: strings.TrimSpace(matches[1]),
		}, true
	}

	if matches := groupedSummaryTitlePattern.FindStringSubmatch(trimmedTitle); len(matches) == 2 {
		return groupedTitleMatch{groupName: humanizeGroupName(matches[1])}, true
	}

	return groupedTitleMatch{}, false
}

func stripConventionalCommitPrefix(title string) string {
	trimmedTitle := strings.TrimSpace(title)
	prefix := conventionalCommitPattern.FindString(trimmedTitle)
	if prefix == "" {
		return trimmedTitle
	}

	remainder := strings.TrimSpace(strings.TrimPrefix(trimmedTitle, prefix))
	lowerRemainder := strings.ToLower(remainder)
	if !strings.HasPrefix(lowerRemainder, "bump ") && !strings.HasPrefix(lowerRemainder, "update ") {
		return trimmedTitle
	}

	return remainder
}

func (match groupedTitleMatch) displayName() string {
	if match.groupName == "" {
		return match.leadDependency
	}
	if match.leadDependency == "" {
		return match.groupName + " group"
	}

	return fmt.Sprintf("%s (%s group)", match.leadDependency, match.groupName)
}

func humanizeGroupName(groupName string) string {
	replacer := strings.NewReplacer("_", " ", "-", " ")
	return strings.Join(strings.Fields(replacer.Replace(strings.TrimSpace(groupName))), " ")
}

func dependencySignalText(title string) string {
	if match, ok := parseGroupedTitle(title); ok {
		return strings.ToLower(match.leadDependency)
	}
	if name, ok := singleDependencyName(title); ok {
		return strings.ToLower(name)
	}
	return ""
}

// keywordTokens splits text into lowercase alphanumeric segments, so "@aws-sdk/client-s3" becomes
// [aws sdk client s3].
func keywordTokens(text string) []string {
	return strings.Fields(keywordSeparatorPattern.ReplaceAllString(strings.ToLower(text), " "))
}

// matchKeywords returns the keywords whose segments appear consecutively among the segments of
// signalText. Matching whole segments keeps "black" from matching "blackfriday" and "tox" from
// matching "toxiproxy", while multi-segment keywords such as "golangci-lint" still match.
func matchKeywords(signalText string, keywords []string) []string {
	tokens := keywordTokens(signalText)
	matches := make([]string, 0, len(keywords))
	seen := make(map[string]struct{}, len(keywords))
	for _, keyword := range keywords {
		if !containsTokenSequence(tokens, keywordTokens(keyword)) {
			continue
		}
		if _, ok := seen[keyword]; ok {
			continue
		}
		seen[keyword] = struct{}{}
		matches = append(matches, keyword)
	}

	sort.Strings(matches)
	return matches
}

func containsTokenSequence(tokens, sequence []string) bool {
	if len(sequence) == 0 {
		return false
	}
	for start := 0; start+len(sequence) <= len(tokens); start++ {
		if slices.Equal(tokens[start:start+len(sequence)], sequence) {
			return true
		}
	}
	return false
}

func inferChangeKind(previousVersion, nextVersion string) ChangeKind {
	// A SHA's leading digits are not a version, e.g. 08eba0b -> 34e1148 is not "major 8 -> 34".
	if isCommitSHA(previousVersion) || isCommitSHA(nextVersion) {
		return ChangeUnknown
	}

	fromVersion, ok := parseSemanticVersion(previousVersion)
	if !ok {
		return ChangeUnknown
	}

	toVersion, ok := parseSemanticVersion(nextVersion)
	if !ok {
		return ChangeUnknown
	}

	switch {
	case fromVersion.major != toVersion.major:
		return ChangeMajor
	case fromVersion.minor != toVersion.minor:
		return ChangeMinor
	case fromVersion.patch != toVersion.patch:
		return ChangePatch
	default:
		return ChangeUnknown
	}
}

// containsGroupedMajorUpdate reports whether a grouped PR body lists a major update. Only
// Dependabot's own update lines and table rows are read, so "from X to Y" text quoted in release
// notes or changelogs is ignored, including when no update list is recognized.
func containsGroupedMajorUpdate(body string) bool {
	for _, update := range groupedBodyUpdates(body) {
		if inferChangeKind(update.from, update.to) == ChangeMajor {
			return true
		}
	}

	return false
}

type bodyUpdate struct {
	name string
	from string
	to   string
}

// groupedBodyUpdates reads Dependabot's update lines and table rows from a grouped PR body.
func groupedBodyUpdates(body string) []bodyUpdate {
	body = strings.TrimSpace(body)
	var updates []bodyUpdate
	for _, match := range groupedUpdateLinePattern.FindAllStringSubmatch(body, -1) {
		updates = append(updates, bodyUpdate{name: match[1], from: match[2], to: match[3]})
	}
	for _, match := range groupedUpdateRowPattern.FindAllStringSubmatch(body, -1) {
		name := match[1]
		if name == "" {
			name = match[2]
		}
		updates = append(updates, bodyUpdate{name: name, from: match[3], to: match[4]})
	}
	return updates
}

// groupedDependencies returns the distinct packages a grouped PR updates, starting with the lead
// dependency named in its title.
func groupedDependencies(title, body string) []string {
	var names []string
	seen := make(map[string]struct{})
	add := func(name string) {
		name = strings.TrimSpace(name)
		key := strings.ToLower(name)
		if _, ok := seen[key]; ok || name == "" {
			return
		}
		seen[key] = struct{}{}
		names = append(names, name)
	}
	if match, ok := parseGroupedTitle(title); ok {
		add(match.leadDependency)
	}
	for _, update := range groupedBodyUpdates(body) {
		add(update.name)
	}
	return names
}

// parseSemanticVersion parses the leading version of value, ignoring requirement operators such as
// ">=", "~=", "^", or "~>".
func parseSemanticVersion(value string) (semanticVersion, bool) {
	matches := versionPattern.FindStringSubmatch(strings.TrimLeft(strings.TrimSpace(value), "<>=~^! "))
	if len(matches) == 0 {
		return semanticVersion{}, false
	}

	version := semanticVersion{}
	major, err := strconv.Atoi(matches[1])
	if err != nil {
		return semanticVersion{}, false
	}
	version.major = major

	if len(matches) > 2 && matches[2] != "" {
		minor, err := strconv.Atoi(matches[2])
		if err != nil {
			return semanticVersion{}, false
		}
		version.minor = minor
	}

	if len(matches) > 3 && matches[3] != "" {
		patch, err := strconv.Atoi(matches[3])
		if err != nil {
			return semanticVersion{}, false
		}
		version.patch = patch
	}

	return version, true
}
