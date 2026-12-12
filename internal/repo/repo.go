// Package repo identifies the GitHub repository a run targets by its host, owner and name.
package repo

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// DefaultHost is the host of a bare OWNER/REPO when GH_HOST is unset.
const DefaultHost = "github.com"

// pattern matches HOST/OWNER/REPO. An owner may contain underscores because GitHub Enterprise Cloud
// adds _SHORTCODE to the username of every managed user, such as mona-cat_octo.
var pattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*/[a-zA-Z0-9][a-zA-Z0-9_-]*/[a-zA-Z0-9_.-]+$`)

// Repository is a GitHub repository. GitHub compares hosts, owners and names case-insensitively,
// so a Repository holds them in lowercase and two values name the same repository exactly when
// they are equal. The zero Repository names none, which leaves gh to infer the repository from
// the current directory.
type Repository struct {
	host  string
	owner string
	name  string
}

// Parse reads a [HOST/]OWNER/REPO. A bare OWNER/REPO is on defaultHost, so the caller decides the
// default (GH_HOST when set, else DefaultHost); when defaultHost is empty, a bare form is rejected.
func Parse(s, defaultHost string) (Repository, error) {
	full := strings.TrimSpace(s)
	if strings.Count(full, "/") == 1 && defaultHost != "" {
		full = defaultHost + "/" + full
	}
	if !pattern.MatchString(full) {
		return Repository{}, invalid(full)
	}
	parts := strings.Split(strings.ToLower(full), "/")
	for _, part := range parts[1:] {
		if part == "." || part == ".." {
			return Repository{}, invalid(full)
		}
	}
	return Repository{host: parts[0], owner: parts[1], name: parts[2]}, nil
}

// MustParse is like Parse but panics on an invalid repository. It is intended for tests and
// hard-coded values.
func MustParse(s, defaultHost string) Repository {
	r, err := Parse(s, defaultHost)
	if err != nil {
		panic(err)
	}
	return r
}

// FromURL reads the repository of a repository URL such as https://github.com/OWNER/REPO, the
// form gh reports for a repository.
func FromURL(raw string) (Repository, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return Repository{}, fmt.Errorf("invalid repository URL %q", raw)
	}
	r, err := Parse(parsed.Host+parsed.Path, "")
	if err != nil {
		return Repository{}, fmt.Errorf("invalid repository URL %q: %w", raw, err)
	}
	return r, nil
}

// FromPullRequestURL reads the repository of a pull request URL such as
// https://github.com/OWNER/REPO/pull/12. It names a discovered PR's repository, host included,
// when the run was given none.
func FromPullRequestURL(raw string) (Repository, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return Repository{}, fmt.Errorf("invalid pull request URL %q", raw)
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) != 4 || parts[2] != "pull" {
		return Repository{}, fmt.Errorf("invalid pull request URL %q", raw)
	}
	r, err := Parse(parsed.Host+"/"+parts[0]+"/"+parts[1], "")
	if err != nil {
		return Repository{}, fmt.Errorf("invalid pull request URL %q: %w", raw, err)
	}
	return r, nil
}

func invalid(repository string) error {
	return fmt.Errorf("invalid repository %q (want [HOST/]OWNER/REPO)", repository)
}

// IsZero reports whether r names no repository.
func (r Repository) IsZero() bool {
	return r == Repository{}
}

// String formats r as HOST/OWNER/REPO in lowercase, the form of a repository key in the config
// file. The zero Repository formats as "".
func (r Repository) String() string {
	if r.IsZero() {
		return ""
	}
	return r.host + "/" + r.owner + "/" + r.name
}

// Host returns the repository's host, such as github.com.
func (r Repository) Host() string {
	return r.host
}

// Owner returns the account that owns the repository.
func (r Repository) Owner() string {
	return r.owner
}

// Name returns the repository's name within its owner.
func (r Repository) Name() string {
	return r.name
}

// Same reports whether r and other name the same repository.
func (r Repository) Same(other Repository) bool {
	return r == other
}

// RepoArgs returns the gh flag that targets r, such as --repo github.com/OWNER/REPO, for gh
// commands such as pr and run. It returns none for the zero Repository, so gh infers the
// repository from the current directory.
func (r Repository) RepoArgs() []string {
	if r.IsZero() {
		return nil
	}
	return []string{"--repo", r.String()}
}

// HostnameArgs returns the gh api flag that sends a request to r's host. gh api otherwise uses
// its own default host, which need not be r's.
func (r Repository) HostnameArgs() []string {
	if r.IsZero() {
		return nil
	}
	return []string{"--hostname", r.host}
}
