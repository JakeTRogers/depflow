package dependabot

import (
	"fmt"
	"slices"
	"strings"
)

// FilterOptions describes the operator-selected subset of Dependabot PRs to act on.
// Allow-list fields (ChangeKinds, DependencyTypes, Ecosystems, Dependencies) impose no restriction
// when empty, and the zero value keeps every PR, drafts included.
type FilterOptions struct {
	ChangeKinds         []ChangeKind
	DependencyTypes     []DependencyType
	Ecosystems          []string
	ExcludeEcosystems   []string
	Dependencies        []string
	ExcludeDependencies []string
	RequireLabels       []string
	ExcludeLabels       []string
	SkipGrouped         bool
	SecurityOnly        bool
	ExcludeDrafts       bool
}

// ExcludedPR pairs a filtered-out PR with the reason it was excluded.
type ExcludedPR struct {
	PR     PR
	Reason string
}

// Filter partitions prs into included and excluded sets based on opts. The first matching
// exclusion rule determines the reported reason.
func Filter(prs []PR, opts FilterOptions) (included []PR, excluded []ExcludedPR) {
	included = make([]PR, 0, len(prs))
	for _, pr := range prs {
		if reason, ok := exclusionReason(pr, opts); ok {
			excluded = append(excluded, ExcludedPR{PR: pr, Reason: reason})
			continue
		}
		included = append(included, pr)
	}
	return included, excluded
}

func exclusionReason(pr PR, opts FilterOptions) (string, bool) {
	if opts.ExcludeDrafts && pr.Draft {
		return "draft PR (use --include-drafts to include)", true
	}

	if len(opts.ChangeKinds) > 0 {
		kind := pr.Classification.EffectiveChangeKind()
		if !containsChangeKind(opts.ChangeKinds, kind) {
			return fmt.Sprintf("change-kind %q not in --change-kind allow-list", kind), true
		}
	}

	if len(opts.DependencyTypes) > 0 && !slices.Contains(opts.DependencyTypes, pr.Classification.DependencyType) {
		return fmt.Sprintf("dependency type %q not in --dependency-type allow-list", pr.Classification.DependencyType), true
	}

	ecosystem := NormalizeEcosystem(pr.Classification.Ecosystem)
	if matchesAnyEcosystem(ecosystem, opts.ExcludeEcosystems) {
		return fmt.Sprintf("ecosystem %q excluded by --exclude-ecosystem", pr.Classification.Ecosystem), true
	}
	if len(opts.Ecosystems) > 0 && !matchesAnyEcosystem(ecosystem, opts.Ecosystems) {
		return fmt.Sprintf("ecosystem %q not in --ecosystem allow-list", pr.Classification.Ecosystem), true
	}

	dependency := strings.ToLower(pr.Classification.DependencyName)
	if containsAnySubstring(dependency, opts.ExcludeDependencies) {
		return fmt.Sprintf("dependency %q excluded by --exclude-dependency", pr.Classification.DependencyName), true
	}
	if len(opts.Dependencies) > 0 && !containsAnySubstring(dependency, opts.Dependencies) {
		return fmt.Sprintf("dependency %q not in --dependency allow-list", pr.Classification.DependencyName), true
	}

	if label, ok := firstMatchingLabel(pr.Labels, opts.ExcludeLabels); ok {
		return fmt.Sprintf("label %q excluded by --exclude-label", label), true
	}
	if missing, ok := firstMissingLabel(pr.Labels, opts.RequireLabels); ok {
		return fmt.Sprintf("missing required label %q", missing), true
	}

	if opts.SkipGrouped && pr.Classification.Grouped {
		return "grouped update excluded by --skip-grouped", true
	}

	if opts.SecurityOnly && !pr.Classification.Security.Update {
		return "not a security update (--security-only)", true
	}

	return "", false
}

func containsChangeKind(kinds []ChangeKind, kind ChangeKind) bool {
	return slices.Contains(kinds, kind)
}

// ecosystemAliases maps dependabot.yml package-ecosystem names to the names Dependabot uses in
// its branch names, which is where PR ecosystems are read from.
var ecosystemAliases = map[string]string{
	"actions":      "github-actions",
	"go":           "go-modules",
	"gomod":        "go-modules",
	"gitsubmodule": "submodules",
	"mix":          "hex",
	"npm":          "npm-and-yarn",
	"pnpm":         "npm-and-yarn",
	"yarn":         "npm-and-yarn",
}

// NormalizeEcosystem returns the canonical form of an ecosystem name, so "go_modules", "gomod",
// and "Go-Modules" all compare equal to the "go-modules" ecosystem of a Dependabot branch.
func NormalizeEcosystem(value string) string {
	normalized := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(value)), "_", "-")
	if alias, ok := ecosystemAliases[normalized]; ok {
		return alias
	}
	return normalized
}

func matchesAnyEcosystem(ecosystem string, candidates []string) bool {
	for _, c := range candidates {
		if ecosystem == NormalizeEcosystem(c) {
			return true
		}
	}
	return false
}

func containsAnySubstring(value string, candidates []string) bool {
	for _, c := range candidates {
		c = strings.ToLower(strings.TrimSpace(c))
		if c != "" && strings.Contains(value, c) {
			return true
		}
	}
	return false
}

func firstMatchingLabel(labels []string, candidates []string) (string, bool) {
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		for _, label := range labels {
			if strings.EqualFold(label, c) {
				return label, true
			}
		}
	}
	return "", false
}

func firstMissingLabel(labels []string, required []string) (string, bool) {
	for _, r := range required {
		r = strings.TrimSpace(r)
		found := false
		for _, label := range labels {
			if strings.EqualFold(label, r) {
				found = true
				break
			}
		}
		if !found {
			return r, true
		}
	}
	return "", false
}
