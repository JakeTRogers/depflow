// Package merge names the merge method a run merges its pull requests with.
package merge

import (
	"fmt"
	"slices"
)

// Method is a merge method: how GitHub combines a pull request into its base branch, by a merge
// commit, a squash, or a rebase. Only ParseMethod and Methods make one, so every non-zero Method is
// valid. The zero Method names none, and is an error wherever a merge method is needed.
type Method struct {
	name string
}

// methods are the merge methods GitHub offers.
var methods = []Method{{"merge"}, {"squash"}, {"rebase"}}

// ParseMethod reads a merge method's name: merge, squash, or rebase, spelled exactly.
func ParseMethod(s string) (Method, error) {
	for _, method := range methods {
		if method.name == s {
			return method, nil
		}
	}
	return Method{}, fmt.Errorf("invalid merge method %q (want merge, squash, or rebase)", s)
}

// Methods returns every merge method, in the order GitHub lists them: merge, squash, rebase.
func Methods() []Method {
	return slices.Clone(methods)
}

// MustParseMethod is like ParseMethod but panics on an invalid merge method. It is intended for
// tests.
func MustParseMethod(s string) Method {
	method, err := ParseMethod(s)
	if err != nil {
		panic(err)
	}
	return method
}

// IsZero reports whether m names no merge method.
func (m Method) IsZero() bool {
	return m == Method{}
}

// String returns the merge method's name, such as squash. The zero Method formats as "".
func (m Method) String() string {
	return m.name
}

// MarshalText encodes m as its name, so the JSON and YAML encoders print it as a string.
func (m Method) MarshalText() ([]byte, error) {
	return []byte(m.name), nil
}
