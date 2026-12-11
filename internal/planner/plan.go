// Package planner builds deterministic processing plans for Dependabot PRs.
package planner

import (
	"fmt"
	"sort"
	"strings"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
)

// Bucket is the deterministic milestone-1 processing class for a PR.
type Bucket string

const (
	// BucketCI prioritizes GitHub Actions updates first.
	BucketCI Bucket = "ci"
	// BucketDevTooling prioritizes developer tooling after CI updates.
	BucketDevTooling Bucket = "developer-tooling"
	// BucketPatch keeps low-risk patch updates early.
	BucketPatch Bucket = "patch"
	// BucketMinor keeps standard minor updates after patch updates.
	BucketMinor Bucket = "minor"
	// BucketGrouped pushes grouped updates later than simple single-package updates.
	BucketGrouped Bucket = "grouped"
	// BucketUnknown keeps insufficiently classified updates in a conservative late bucket.
	BucketUnknown Bucket = "unknown"
	// BucketMajor keeps major updates last.
	BucketMajor Bucket = "major"
)

// PlannedPR is a planned queue entry with its bucket and rationale.
type PlannedPR struct {
	PR     dependabot.PR
	Bucket Bucket
	Reason string
}

// Plan is the deterministic ordering returned by milestone 1.
type Plan struct {
	Items []PlannedPR
}

// Build returns the deterministic milestone-1 processing order.
func Build(prs []dependabot.PR) Plan {
	items := make([]PlannedPR, 0, len(prs))
	for _, pr := range prs {
		bucket := selectBucket(pr.Classification)
		reason := buildReason(pr.Classification, bucket)
		if security := pr.Classification.Security; security.Update {
			reason += fmt.Sprintf("; fixes a %s-severity Dependabot alert", displaySeverity(security.Severity))
		}
		items = append(items, PlannedPR{
			PR:     pr,
			Bucket: bucket,
			Reason: reason,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		left := items[i]
		right := items[j]

		// Non-releasing PRs go first, so every PR that does not release merges before the first one
		// that does.
		leftReleaseRank := releaseImpactRank(left.PR.Classification.ReleaseImpact)
		rightReleaseRank := releaseImpactRank(right.PR.Classification.ReleaseImpact)
		if less, differ := lessByRank(leftReleaseRank, rightReleaseRank); differ {
			return less
		}

		leftBucketRank := bucketRank(left.Bucket)
		rightBucketRank := bucketRank(right.Bucket)
		if less, differ := lessByRank(leftBucketRank, rightBucketRank); differ {
			return less
		}

		// Within a bucket, security updates go first, most severe first.
		leftSecurityRank := securityRank(left.PR.Classification.Security)
		rightSecurityRank := securityRank(right.PR.Classification.Security)
		if less, differ := lessByRank(leftSecurityRank, rightSecurityRank); differ {
			return less
		}

		leftChangeRank := changeKindRank(left.PR.Classification.ChangeKind)
		rightChangeRank := changeKindRank(right.PR.Classification.ChangeKind)
		if less, differ := lessByRank(leftChangeRank, rightChangeRank); differ {
			return less
		}

		leftEcosystem := strings.ToLower(left.PR.Classification.Ecosystem)
		rightEcosystem := strings.ToLower(right.PR.Classification.Ecosystem)
		if leftEcosystem != rightEcosystem {
			return leftEcosystem < rightEcosystem
		}

		leftDependency := strings.ToLower(left.PR.Classification.DependencyName)
		rightDependency := strings.ToLower(right.PR.Classification.DependencyName)
		if leftDependency == "" {
			leftDependency = strings.ToLower(left.PR.Title)
		}
		if rightDependency == "" {
			rightDependency = strings.ToLower(right.PR.Title)
		}
		if leftDependency != rightDependency {
			return leftDependency < rightDependency
		}

		if left.PR.Title != right.PR.Title {
			return left.PR.Title < right.PR.Title
		}

		return left.PR.Number < right.PR.Number
	})

	return Plan{Items: items}
}

// BuildOrdered classifies prs like Build but orders the plan by the PR numbers in order.
// PRs whose numbers are absent from order keep their Build order after all ordered PRs.
func BuildOrdered(prs []dependabot.PR, order []int) Plan {
	plan := Build(prs)

	position := make(map[int]int, len(order))
	for index, number := range order {
		if _, seen := position[number]; !seen {
			position[number] = index
		}
	}

	rank := func(item PlannedPR) int {
		if index, ok := position[item.PR.Number]; ok {
			return index
		}
		return len(order)
	}

	sort.SliceStable(plan.Items, func(i, j int) bool {
		return rank(plan.Items[i]) < rank(plan.Items[j])
	})

	return plan
}

func selectBucket(classification dependabot.Classification) Bucket {
	switch {
	case classification.HasMajorVersionBump():
		return BucketMajor
	case classification.Grouped && classification.DependencyType == dependabot.DependencyDevelopment:
		// A group of development dependencies only is tooling, not a riskier mixed update.
		return BucketDevTooling
	case classification.Grouped:
		return BucketGrouped
	case classification.CI:
		return BucketCI
	case classification.DeveloperTooling:
		return BucketDevTooling
	case classification.ChangeKind == dependabot.ChangePatch:
		return BucketPatch
	case classification.ChangeKind == dependabot.ChangeMinor:
		return BucketMinor
	default:
		return BucketUnknown
	}
}

// Ranks order PRs within the plan: a lower rank is processed first. Release-impact ranks come
// before bucket ranks, so the sort compares them first.
const (
	releaseRankNonReleasing = iota + 1
	releaseRankUnknown
	releaseRankReleasing
)

const (
	bucketRankCI = iota + 1
	bucketRankDevTooling
	bucketRankPatch
	bucketRankMinor
	bucketRankGrouped
	bucketRankUnknown
	bucketRankMajor
	// bucketRankUnrecognized sorts any bucket this package does not define after the known ones.
	bucketRankUnrecognized
)

// lessByRank reports whether left sorts before right. differ is false when the ranks tie, so the
// caller moves on to the next tie-breaker.
func lessByRank(left, right int) (less, differ bool) {
	return left < right, left != right
}

// releaseImpactRank orders non-releasing PRs first, then unknown, then releasing. An empty release
// impact counts as unknown, so a classification without a commit type keeps the bucket order.
func releaseImpactRank(impact dependabot.ReleaseImpact) int {
	switch impact {
	case dependabot.ReleaseNonReleasing:
		return releaseRankNonReleasing
	case dependabot.ReleaseReleasing:
		return releaseRankReleasing
	default:
		return releaseRankUnknown
	}
}

func bucketRank(bucket Bucket) int {
	switch bucket {
	case BucketCI:
		return bucketRankCI
	case BucketDevTooling:
		return bucketRankDevTooling
	case BucketPatch:
		return bucketRankPatch
	case BucketMinor:
		return bucketRankMinor
	case BucketGrouped:
		return bucketRankGrouped
	case BucketUnknown:
		return bucketRankUnknown
	case BucketMajor:
		return bucketRankMajor
	default:
		return bucketRankUnrecognized
	}
}

func securityRank(security dependabot.SecurityStatus) int {
	if !security.Update {
		return dependabot.SeverityRank("") + 1
	}
	return dependabot.SeverityRank(security.Severity)
}

func displaySeverity(severity string) string {
	if severity == "" {
		return "unknown"
	}
	return severity
}

func changeKindRank(kind dependabot.ChangeKind) int {
	switch kind {
	case dependabot.ChangePatch:
		return 1
	case dependabot.ChangeMinor:
		return 2
	case dependabot.ChangeUnknown:
		return 3
	case dependabot.ChangeMajor:
		return 4
	default:
		return 5
	}
}

func buildReason(classification dependabot.Classification, bucket Bucket) string {
	switch bucket {
	case BucketCI:
		return "GitHub Actions ecosystem update sorts first"
	case BucketDevTooling:
		return devToolingReason(classification)
	case BucketPatch:
		if classification.PreviousVersion != "" && classification.NextVersion != "" {
			return fmt.Sprintf("patch update from %s to %s", classification.PreviousVersion, classification.NextVersion)
		}
		return "low-risk patch update"
	case BucketMinor:
		if classification.PreviousVersion != "" && classification.NextVersion != "" {
			return fmt.Sprintf("minor update from %s to %s", classification.PreviousVersion, classification.NextVersion)
		}
		return "minor update"
	case BucketGrouped:
		return "grouped update sorts after simple low-risk updates"
	case BucketUnknown:
		if classification.IsCommitUpdate() {
			return fmt.Sprintf("commit update from %s to %s has no version impact; kept in the conservative unknown bucket", shortSHA(classification.PreviousVersion), shortSHA(classification.NextVersion))
		}
		return "insufficient metadata for a low-risk bucket; kept in the conservative unknown bucket"
	case BucketMajor:
		if classification.PreviousVersion != "" && classification.NextVersion != "" {
			return fmt.Sprintf("major update from %s to %s sorts last", classification.PreviousVersion, classification.NextVersion)
		}
		if classification.ContainsMajorUpdate {
			return "contains at least one major version bump; sorts last"
		}
		return "major update sorts last"
	default:
		return "deterministic tie-breakers applied"
	}
}

// devToolingReason names what made a PR developer tooling: its development dependency type, its
// keyword matches, or both.
func devToolingReason(classification dependabot.Classification) string {
	if classification.Grouped && classification.DependencyType == dependabot.DependencyDevelopment {
		return "grouped update of development dependencies only"
	}

	var sources []string
	if classification.DependencyType == dependabot.DependencyDevelopment {
		sources = append(sources, "development dependency")
	}
	if len(classification.DevToolingKeywords) > 0 {
		sources = append(sources, fmt.Sprintf("matched developer tooling keyword(s): %s", strings.Join(classification.DevToolingKeywords, ", ")))
	}
	if len(sources) == 0 {
		return "developer tooling update"
	}
	return strings.Join(sources, "; ")
}

// shortSHA abbreviates a full 40-character commit SHA to git's default seven characters and
// leaves anything else, such as the version side of a mixed range, unchanged.
func shortSHA(value string) string {
	if len(value) == 40 {
		return value[:7]
	}
	return value
}
