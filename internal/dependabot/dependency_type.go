package dependabot

import (
	"strings"

	"go.yaml.in/yaml/v3"
)

// DependencyType is how the manifest declares the dependency a PR updates, as Dependabot reports
// it in the metadata block of the PR's first commit.
type DependencyType string

const (
	// DependencyUnknown means the commit metadata was missing, unreadable, or incomplete.
	DependencyUnknown DependencyType = "unknown"
	// DependencyProduction is a direct dependency the manifest declares for production use.
	DependencyProduction DependencyType = "production"
	// DependencyDevelopment is a direct dependency the manifest declares for development only.
	DependencyDevelopment DependencyType = "development"
	// DependencyIndirect is a transitive dependency.
	DependencyIndirect DependencyType = "indirect"
)

// ParseDependencyType parses a case-insensitive --dependency-type flag value into a DependencyType.
func ParseDependencyType(value string) (DependencyType, bool) {
	switch dependencyType := DependencyType(strings.ToLower(strings.TrimSpace(value))); dependencyType {
	case DependencyProduction, DependencyDevelopment, DependencyIndirect, DependencyUnknown:
		return dependencyType, true
	default:
		return "", false
	}
}

const (
	metadataStart = "---\nupdated-dependencies:"
	metadataEnd   = "\n..."
)

type updatedDependency struct {
	Type string `yaml:"dependency-type"`
}

// parseDependencyType reads the dependency type from the "updated-dependencies" YAML block that
// Dependabot appends to its commit messages. A PR that updates several dependencies reports the
// least development-like of them, in the order production, unknown, indirect, development, so it
// is development only when every entry is a development dependency.
func parseDependencyType(commitMessage string) DependencyType {
	entries, ok := updatedDependencies(commitMessage)
	if !ok || len(entries) == 0 {
		return DependencyUnknown
	}

	result := DependencyDevelopment
	for _, entry := range entries {
		if dependencyType := fromMetadataType(entry.Type); dependencyTypeRank(dependencyType) > dependencyTypeRank(result) {
			result = dependencyType
		}
	}
	return result
}

func updatedDependencies(commitMessage string) ([]updatedDependency, bool) {
	message := strings.ReplaceAll(commitMessage, "\r\n", "\n")
	start := strings.Index(message, metadataStart)
	if start < 0 {
		return nil, false
	}
	block := message[start+len("---\n"):]
	if end := strings.Index(block, metadataEnd); end >= 0 {
		block = block[:end]
	}

	var metadata struct {
		Dependencies []updatedDependency `yaml:"updated-dependencies"`
	}
	if err := yaml.Unmarshal([]byte(block), &metadata); err != nil {
		return nil, false
	}
	return metadata.Dependencies, true
}

// fromMetadataType maps a Dependabot "dependency-type" value to a DependencyType.
func fromMetadataType(value string) DependencyType {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "direct:production":
		return DependencyProduction
	case "direct:development":
		return DependencyDevelopment
	case "indirect":
		return DependencyIndirect
	default:
		return DependencyUnknown
	}
}

func dependencyTypeRank(dependencyType DependencyType) int {
	switch dependencyType {
	case DependencyDevelopment:
		return 0
	case DependencyIndirect:
		return 1
	case DependencyUnknown:
		return 2
	default:
		return 3
	}
}
