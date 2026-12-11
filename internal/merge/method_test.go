package merge

import (
	"fmt"
	"testing"
)

func TestParseMethod(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"merge", "squash", "rebase"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			method, err := ParseMethod(name)
			if err != nil {
				t.Fatalf("ParseMethod(%q) error = %v", name, err)
			}
			if method.IsZero() || method.String() != name {
				t.Fatalf("ParseMethod(%q) = %q (IsZero %v), want %q", name, method, method.IsZero(), name)
			}
		})
	}
}

func TestParseMethodRejectsInvalidMethods(t *testing.T) {
	t.Parallel()

	// Spelling is exact: GitHub CLI's flags are lowercase, and a stray space or case change is a
	// mistake to report, not to repair.
	for _, input := range []string{"", "Squash", "SQUASH", " squash", "squash\n", "fast-forward", "--squash", "--admin"} {
		t.Run(input, func(t *testing.T) {
			t.Parallel()

			method, err := ParseMethod(input)
			want := fmt.Sprintf("invalid merge method %q (want merge, squash, or rebase)", input)
			if err == nil || err.Error() != want {
				t.Fatalf("ParseMethod(%q) error = %v, want %q", input, err, want)
			}
			if !method.IsZero() {
				t.Fatalf("ParseMethod(%q) = %q on error, want the zero Method", input, method)
			}
		})
	}
}

func TestZeroMethod(t *testing.T) {
	t.Parallel()

	var zero Method
	if !zero.IsZero() || zero.String() != "" {
		t.Fatalf("zero Method: IsZero() = %v, String() = %q; want true, empty", zero.IsZero(), zero.String())
	}
}

func TestMustParseMethod(t *testing.T) {
	t.Parallel()

	if got := MustParseMethod("squash"); got.String() != "squash" {
		t.Fatalf("MustParseMethod(squash) = %q", got)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("MustParseMethod did not panic for an invalid method")
		}
	}()
	MustParseMethod("fast-forward")
}

func TestMethodsListsEveryMethodInGitHubsOrder(t *testing.T) {
	t.Parallel()

	methods := Methods()
	if got := fmt.Sprint(methods); got != "[merge squash rebase]" {
		t.Fatalf("Methods() = %s, want [merge squash rebase]", got)
	}
	for _, method := range methods {
		if parsed := MustParseMethod(method.String()); parsed != method {
			t.Fatalf("Methods() holds %q, which does not equal the parsed %q", method, parsed)
		}
	}
	methods[0] = Method{}
	if Methods()[0].IsZero() {
		t.Fatal("changing the slice Methods returned changed the next one")
	}
}

func TestNamedMethodsEqualTheParsedOnes(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		method Method
		name   string
	}{
		{Merge(), "merge"},
		{Squash(), "squash"},
		{Rebase(), "rebase"},
	} {
		if parsed := MustParseMethod(test.name); test.method != parsed {
			t.Fatalf("method = %q, want it to equal the parsed %q", test.method, parsed)
		}
	}
}

func TestMethodMarshalsAsItsName(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		method Method
		want   string
	}{
		{MustParseMethod("rebase"), "rebase"},
		{Method{}, ""},
	} {
		text, err := test.method.MarshalText()
		if err != nil || string(text) != test.want {
			t.Fatalf("MarshalText() = %q, %v; want %q", text, err, test.want)
		}
	}
}
