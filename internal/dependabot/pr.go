package dependabot

import (
	"strings"
)

// PR is the normalized Dependabot pull request shape used by planning.
type PR struct {
	Number         int
	Title          string
	URL            string
	Author         string
	BaseRef        string
	HeadRef        string
	Labels         []string
	Draft          bool
	Classification Classification
}

// RawPR is an open pull request as GitHub reports it, before classification.
type RawPR struct {
	Number  int
	Title   string
	Body    string
	URL     string
	Author  string
	BaseRef string
	HeadRef string
	Labels  []string
	Draft   bool
	// FirstCommitMessage is the message of the PR's first commit, where Dependabot records the
	// updated dependencies; empty when it could not be read.
	FirstCommitMessage string
}

// Normalize classifies raw into the normalized Dependabot shape. ok is false when Dependabot did
// not open raw.
func Normalize(raw RawPR) (PR, bool) {
	author := strings.TrimSpace(raw.Author)
	if !IsAuthor(author) {
		return PR{}, false
	}

	labels := make([]string, 0, len(raw.Labels))
	for _, label := range raw.Labels {
		name := strings.TrimSpace(label)
		if name == "" {
			continue
		}
		labels = append(labels, name)
	}

	return PR{
		Number:  raw.Number,
		Title:   raw.Title,
		URL:     raw.URL,
		Author:  author,
		BaseRef: raw.BaseRef,
		HeadRef: raw.HeadRef,
		Labels:  labels,
		Draft:   raw.Draft,
		Classification: classify(
			raw.Title,
			raw.Body,
			raw.HeadRef,
			labels,
		).withDependencyType(parseDependencyType(raw.FirstCommitMessage)),
	}, true
}
