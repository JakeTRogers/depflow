package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

var tool = repo.MustParse("git.example.com/acme/tool", "")

func TestPreferencesRoundTrip(t *testing.T) {
	t.Setenv("DEPFLOW_MERGE_METHOD", "rebase")
	path := filepath.Join(t.TempDir(), "config.yaml")
	err := Update(path, func(document *Document) error {
		if err := document.Set(repo.Repository{}, MergeMethod, "squash"); err != nil {
			return err
		}
		return document.Set(repo.MustParse("git.example.com/Acme/Tool", ""), MergeMethod, "merge")
	})
	if err != nil {
		t.Fatal(err)
	}
	document, err := Load(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if *document.MergeMethod != "squash" || *document.Repositories["git.example.com/acme/tool"].MergeMethod != "merge" {
		t.Fatalf("wrong saved settings: %+v", document)
	}
	value, err := document.Resolve(tool, "", false)
	if err != nil || value.Method.String() != "rebase" || value.Source != "DEPFLOW_MERGE_METHOD" {
		t.Fatalf("environment resolution = %+v, %v", value, err)
	}
	value, err = document.Resolve(tool, "squash", true)
	if err != nil || value.Method.String() != "squash" || value.Source != "--merge-method" {
		t.Fatalf("flag resolution = %+v, %v", value, err)
	}
	if err := os.Unsetenv("DEPFLOW_MERGE_METHOD"); err != nil {
		t.Fatal(err)
	}
	value, err = document.Resolve(tool, "", false)
	if err != nil || value.Method.String() != "merge" || !strings.Contains(value.Source, "repository") {
		t.Fatalf("repo resolution = %+v, %v", value, err)
	}
	if err := Update(path, func(document *Document) error { return document.Reset(tool, MergeMethod) }); err != nil {
		t.Fatal(err)
	}
	document, err = Load(path, false)
	if err != nil {
		t.Fatal(err)
	}
	value, err = document.Resolve(tool, "", false)
	if err != nil || value.Method.String() != "squash" || value.Source != "global preference" {
		t.Fatalf("inheritance = %+v, %v", value, err)
	}
}

func TestDocumentedConfiguration(t *testing.T) {
	t.Parallel()
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "configuration.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(page), "## The configuration file\n")
	if !ok {
		t.Fatal("documented configuration section not found")
	}
	_, block, ok := strings.Cut(section, "\n```yaml\n")
	if !ok {
		t.Fatal("documented configuration YAML block not found")
	}
	example, _, ok := strings.Cut(block, "\n```")
	if !ok {
		t.Fatal("documented configuration YAML block is not closed")
	}
	document, err := Parse([]byte(example))
	if err != nil {
		t.Fatalf("documented configuration is invalid: %v", err)
	}
	if document.MergeMethod == nil || len(document.Repositories) == 0 {
		t.Fatal("documented configuration must demonstrate global and repository preferences")
	}
}

func TestLoadAcceptsAManagedUsersRepository(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := "version: 1\nrepositories:\n  github.com/jdoe_acme/tool:\n    merge-method: rebase\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := Load(path, false)
	if err != nil {
		t.Fatal(err)
	}
	settings, ok := document.Repositories["github.com/jdoe_acme/tool"]
	if !ok || settings.MergeMethod == nil || *settings.MergeMethod != "rebase" {
		t.Fatalf("repository preference = %+v, want rebase", document.Repositories)
	}
}

func TestInvalidDocuments(t *testing.T) {
	t.Parallel()
	for _, data := range []string{
		"version: 2", "merge-method: invalid", "merge-method: 42", "typo: squash", "[broken",
		"repositories:\n  owner/repo:\n    merge-method: squash", "repositories:\n  github.com/owner/repo:\n    merge-method: wrong",
		"repositories:\n  github.com/owner/repo:\n    typo: squash",
		"repositories:\n  github.com/owner/..:\n    merge-method: squash",
	} {
		t.Run(data, func(t *testing.T) {
			t.Parallel()
			if _, err := Parse([]byte(data)); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestInvalidMergeMethodsNameTheirSource(t *testing.T) {
	const want = `invalid merge method "nope" (want merge, squash, or rebase)`
	for _, test := range []struct {
		name, data, prefix string
	}{
		{"global preference", "merge-method: nope", "global preference: "},
		{"repository preference", "repositories:\n  github.com/acme/tool:\n    merge-method: nope", "repository github.com/acme/tool: "},
	} {
		if _, err := Parse([]byte(test.data)); err == nil || err.Error() != test.prefix+want {
			t.Fatalf("%s: Parse error = %v, want %q", test.name, err, test.prefix+want)
		}
	}
	document := Document{Version: 1}
	if err := document.Set(repo.Repository{}, MergeMethod, "nope"); err == nil || err.Error() != want {
		t.Fatalf("Set error = %v, want %q", err, want)
	}
	if document.MergeMethod != nil {
		t.Fatalf("Set saved the invalid method %q", *document.MergeMethod)
	}
	if _, err := document.Resolve(repo.Repository{}, "nope", true); err == nil || err.Error() != "--merge-method: "+want {
		t.Fatalf("Resolve error = %v, want the --merge-method source", err)
	}
	t.Setenv("DEPFLOW_MERGE_METHOD", "nope")
	if _, err := document.Resolve(repo.Repository{}, "", false); err == nil || err.Error() != "DEPFLOW_MERGE_METHOD: "+want {
		t.Fatalf("Resolve error = %v, want the DEPFLOW_MERGE_METHOD source", err)
	}
}

func TestUpdatePreservesOnFailure(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := Update(path, func(document *Document) error { return document.Set(repo.Repository{}, MergeMethod, "merge") }); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	err = Update(path, func(document *Document) error { return errors.New("cancelled") })
	if err == nil {
		t.Fatal("expected error")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatalf("original changed: %s, %v", after, err)
	}
	if err := os.WriteFile(path+".lock", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Update(path, func(document *Document) error { return nil }); err == nil {
		t.Fatal("expected lock conflict")
	}
}

func TestConfigValidationAndDefaults(t *testing.T) {
	t.Setenv("DEPFLOW_MERGE_METHOD", "")
	if _, err := (Document{Version: 1}).Resolve(repo.Repository{}, "", false); err == nil {
		t.Fatal("empty environment must be invalid")
	}
	if err := os.Unsetenv("DEPFLOW_MERGE_METHOD"); err != nil {
		t.Fatal(err)
	}
	document, err := Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	value, err := document.Resolve(repo.Repository{}, "", false)
	if err != nil || value.Method.String() != "merge" || value.Source != "built-in default" {
		t.Fatalf("%+v, %v", value, err)
	}
	if err := document.Set(repo.Repository{}, "bad", "merge"); err == nil {
		t.Fatal("unknown key accepted")
	}
	if err := document.Reset(repo.Repository{}, "bad"); err == nil {
		t.Fatal("unknown reset key accepted")
	}
	if err := document.Reset(repo.Repository{}, ""); err != nil {
		t.Fatal(err)
	}
	path, err := Path(filepath.Join(t.TempDir(), "config.yaml"))
	if err != nil || !filepath.IsAbs(path) {
		t.Fatalf("%s %v", path, err)
	}
	if _, err := Path(""); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, false); err == nil {
		t.Fatal("explicit missing path accepted")
	}
	if _, err := Load(path, true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("bad: key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, false); err == nil {
		t.Fatal("bad file accepted")
	}
}
