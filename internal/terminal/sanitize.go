// Package terminal strips control characters from untrusted strings before they reach a terminal.
package terminal

import (
	"strings"
	"unicode"
)

// Sanitize strips control characters from value, preserving tab/newline/carriage-return: U+0000 to
// U+001F (escape, bell, etc.), U+007F, and U+0080 to U+009F, where some terminals take U+009B for
// the start of an escape sequence. It replaces each byte that is not valid UTF-8 with U+FFFD, since
// some terminals take a lone 0x9B byte for the same thing. Use this on any GitHub-controlled string
// (PR titles, labels, check names, workflow run names) before writing it to a terminal or live
// progress display.
func Sanitize(value string) string {
	// Map hands an invalid byte to the function as U+FFFD, and writes that in its place.
	return strings.Map(func(char rune) rune {
		switch {
		case char == '\t', char == '\n', char == '\r':
			return char
		case unicode.IsControl(char):
			return -1
		default:
			return char
		}
	}, value)
}
