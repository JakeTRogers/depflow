package repo

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		input       string
		defaultHost string
		want        string
	}{
		{name: "bare form takes the default host", input: "acme/tool", defaultHost: DefaultHost, want: "github.com/acme/tool"},
		{name: "bare form takes an enterprise default host", input: "acme/tool", defaultHost: "ghes.example.com", want: "ghes.example.com/acme/tool"},
		{name: "host-qualified form keeps its host", input: "git.example.com/acme/tool", defaultHost: DefaultHost, want: "git.example.com/acme/tool"},
		{name: "host-qualified form needs no default host", input: "git.example.com/acme/tool", want: "git.example.com/acme/tool"},
		{name: "uppercase input is lowercased", input: "GIT.Example.com/Acme/Tool", defaultHost: DefaultHost, want: "git.example.com/acme/tool"},
		{name: "uppercase default host is lowercased", input: "acme/tool", defaultHost: "GHES.example.com", want: "ghes.example.com/acme/tool"},
		{name: "surrounding space is ignored", input: " acme/tool\n", defaultHost: DefaultHost, want: "github.com/acme/tool"},
		{name: "names may contain dots, underscores and dashes", input: "acme/my_tool.go-v2", defaultHost: DefaultHost, want: "github.com/acme/my_tool.go-v2"},
		{name: "managed user owner has an underscore", input: "mona-cat_octo/tool", defaultHost: DefaultHost, want: "github.com/mona-cat_octo/tool"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got, err := Parse(test.input, test.defaultHost)
			if err != nil {
				t.Fatalf("Parse(%q, %q) error = %v", test.input, test.defaultHost, err)
			}
			if got.String() != test.want {
				t.Fatalf("Parse(%q, %q) = %q, want %q", test.input, test.defaultHost, got, test.want)
			}
		})
	}
}

func TestParseRejectsInvalidRepositories(t *testing.T) {
	t.Parallel()

	// The error quotes the repository as checked, with the default host applied, so a bad
	// default host is visible.
	tests := []struct {
		name        string
		input       string
		defaultHost string
		quoted      string
	}{
		{name: "empty", input: "", defaultHost: DefaultHost, quoted: ""},
		{name: "one segment", input: "tool", defaultHost: DefaultHost, quoted: "tool"},
		{name: "too many segments", input: "git.example.com/acme/tool/extra", defaultHost: DefaultHost, quoted: "git.example.com/acme/tool/extra"},
		{name: "trailing slash", input: "acme/tool/", defaultHost: DefaultHost, quoted: "acme/tool/"},
		{name: "bare form without a default host", input: "acme/tool", quoted: "acme/tool"},
		{name: "dot name", input: "github.com/acme/.", defaultHost: DefaultHost, quoted: "github.com/acme/."},
		{name: "dot-dot name", input: "acme/..", defaultHost: DefaultHost, quoted: "github.com/acme/.."},
		{name: "dot owner", input: "github.com/./tool", defaultHost: DefaultHost, quoted: "github.com/./tool"},
		{name: "dot-dot owner", input: "github.com/../tool", defaultHost: DefaultHost, quoted: "github.com/../tool"},
		{name: "URL", input: "https://github.com/acme/tool", defaultHost: DefaultHost, quoted: "https://github.com/acme/tool"},
		{name: "invalid default host", input: "acme/tool", defaultHost: "bad host", quoted: "bad host/acme/tool"},
		{name: "owner starting with an underscore", input: "_acme/tool", defaultHost: DefaultHost, quoted: "github.com/_acme/tool"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got, err := Parse(test.input, test.defaultHost)
			if err == nil {
				t.Fatalf("Parse(%q, %q) = %q, want error", test.input, test.defaultHost, got)
			}
			want := fmt.Sprintf("invalid repository %q (want [HOST/]OWNER/REPO)", test.quoted)
			if err.Error() != want {
				t.Fatalf("Parse(%q, %q) error = %q, want %q", test.input, test.defaultHost, err, want)
			}
			if !got.IsZero() {
				t.Fatalf("Parse(%q, %q) = %q on error, want the zero Repository", test.input, test.defaultHost, got)
			}
		})
	}
}

func TestSame(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		left, right string
		want        bool
	}{
		{name: "identical", left: "github.com/acme/tool", right: "github.com/acme/tool", want: true},
		{name: "case differs", left: "GitHub.com/Acme/Tool", right: "github.com/acme/TOOL", want: true},
		{name: "bare form on the same host", left: "acme/tool", right: "github.com/acme/tool", want: true},
		{name: "host differs", left: "github.com/acme/tool", right: "ghes.example.com/acme/tool", want: false},
		{name: "owner differs", left: "github.com/acme/tool", right: "github.com/other/tool", want: false},
		{name: "name differs", left: "github.com/acme/tool", right: "github.com/acme/other", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			left := MustParse(test.left, DefaultHost)
			right := MustParse(test.right, DefaultHost)
			if got := left.Same(right); got != test.want {
				t.Fatalf("%q.Same(%q) = %v, want %v", left, right, got, test.want)
			}
			if got := right.Same(left); got != test.want {
				t.Fatalf("%q.Same(%q) = %v, want %v", right, left, got, test.want)
			}
		})
	}
}

func TestAccessors(t *testing.T) {
	t.Parallel()

	r := MustParse("GHES.example.com/Acme/Tool", DefaultHost)
	if r.Host() != "ghes.example.com" || r.Owner() != "acme" || r.Name() != "tool" {
		t.Fatalf("Host, Owner, Name = %q, %q, %q; want ghes.example.com, acme, tool", r.Host(), r.Owner(), r.Name())
	}
}

func TestGHArguments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		repository   Repository
		wantRepo     []string
		wantHostname []string
	}{
		{
			name:         "github.com",
			repository:   MustParse("acme/tool", DefaultHost),
			wantRepo:     []string{"--repo", "github.com/acme/tool"},
			wantHostname: []string{"--hostname", "github.com"},
		},
		{
			name:         "enterprise host",
			repository:   MustParse("acme/tool", "ghes.example.com"),
			wantRepo:     []string{"--repo", "ghes.example.com/acme/tool"},
			wantHostname: []string{"--hostname", "ghes.example.com"},
		},
		{
			name: "zero value leaves gh to infer the repository",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if got := test.repository.RepoArgs(); !slices.Equal(got, test.wantRepo) {
				t.Fatalf("RepoArgs() = %#v, want %#v", got, test.wantRepo)
			}
			if got := test.repository.HostnameArgs(); !slices.Equal(got, test.wantHostname) {
				t.Fatalf("HostnameArgs() = %#v, want %#v", got, test.wantHostname)
			}
		})
	}
}

func TestZeroRepository(t *testing.T) {
	t.Parallel()

	var zero Repository
	if !zero.IsZero() || zero.String() != "" {
		t.Fatalf("zero Repository: IsZero() = %v, String() = %q; want true, empty", zero.IsZero(), zero.String())
	}
	if MustParse("acme/tool", DefaultHost).IsZero() {
		t.Fatal("parsed Repository reports IsZero")
	}
}

func TestMustParsePanicsOnInvalidInput(t *testing.T) {
	t.Parallel()

	defer func() {
		if recover() == nil {
			t.Fatal("MustParse did not panic for an invalid repository")
		}
	}()
	MustParse("not a repository", DefaultHost)
}

func TestFromURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		url  string
		want string
	}{
		{name: "github.com", url: "https://github.com/acme/tool", want: "github.com/acme/tool"},
		{name: "enterprise host and mixed case", url: "https://GHES.example.com/Acme/Tool", want: "ghes.example.com/acme/tool"},
		{name: "managed user owner", url: "https://github.com/jdoe_acme/tool", want: "github.com/jdoe_acme/tool"},
		{name: "not https", url: "http://github.com/acme/tool"},
		{name: "no host", url: "https:///acme/tool"},
		{name: "credentials", url: "https://user@github.com/acme/tool"},
		{name: "query", url: "https://github.com/acme/tool?tab=readme"},
		{name: "fragment", url: "https://github.com/acme/tool#readme"},
		{name: "pull request URL", url: "https://github.com/acme/tool/pull/12"},
		{name: "owner only", url: "https://github.com/acme"},
		{name: "unparseable", url: "https://github.com/%zz"},
		{name: "empty", url: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got, err := FromURL(test.url)
			if test.want == "" {
				if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("invalid repository URL %q", test.url)) {
					t.Fatalf("FromURL(%q) = %q, %v; want invalid repository URL error", test.url, got, err)
				}
				return
			}
			if err != nil || got.String() != test.want {
				t.Fatalf("FromURL(%q) = %q, %v; want %q", test.url, got, err, test.want)
			}
		})
	}
}

func TestFromPullRequestURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		url  string
		want string
	}{
		{name: "github.com", url: "https://github.com/acme/tool/pull/12", want: "github.com/acme/tool"},
		{name: "enterprise host and mixed case", url: "https://GHES.example.com/Acme/Tool/pull/12", want: "ghes.example.com/acme/tool"},
		{name: "managed user owner", url: "https://github.com/jdoe_acme/tool/pull/12", want: "github.com/jdoe_acme/tool"},
		{name: "trailing slash", url: "https://github.com/acme/tool/pull/12/", want: "github.com/acme/tool"},
		{name: "not https", url: "http://github.com/acme/tool/pull/12"},
		{name: "no host", url: "https:///acme/tool/pull/12"},
		{name: "repository URL", url: "https://github.com/acme/tool"},
		{name: "issue URL", url: "https://github.com/acme/tool/issues/12"},
		{name: "too short", url: "https://ghes.example.com/pr/12"},
		{name: "invalid owner", url: "https://github.com/_acme/tool/pull/12"},
		{name: "unparseable", url: "https://github.com/%zz/tool/pull/12"},
		{name: "empty", url: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got, err := FromPullRequestURL(test.url)
			if test.want == "" {
				if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("invalid pull request URL %q", test.url)) {
					t.Fatalf("FromPullRequestURL(%q) = %q, %v; want invalid pull request URL error", test.url, got, err)
				}
				return
			}
			if err != nil || got.String() != test.want {
				t.Fatalf("FromPullRequestURL(%q) = %q, %v; want %q", test.url, got, err, test.want)
			}
		})
	}
}
