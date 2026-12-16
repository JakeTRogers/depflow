package terminal

import "testing"

func TestSanitizeStripsTerminalControlBytes(t *testing.T) {
	t.Parallel()

	input := "safe\x00\x1b]8;;https://example.test\x07link\x1b]8;;\x07\tline\nnext\rend\x7f"
	want := "safe]8;;https://example.testlink]8;;\tline\nnext\rend"

	if got := Sanitize(input); got != want {
		t.Fatalf("Sanitize() = %q, want %q", got, want)
	}
}

// U+0080 to U+009F are the C1 controls. Some terminals take U+009B for CSI, the same as ESC [.
func TestSanitizeStripsC1ControlCharacters(t *testing.T) {
	t.Parallel()

	input := "Bump \u009b31mfoo\u0080 from 1.0\u009f to 1.1"
	want := "Bump 31mfoo from 1.0 to 1.1"

	if got := Sanitize(input); got != want {
		t.Fatalf("Sanitize() = %q, want %q", got, want)
	}
}

func TestSanitizeReplacesInvalidUTF8(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "lone C1 byte", input: "Bump \x9b31mfoo", want: "Bump \uFFFD31mfoo"},
		{name: "truncated character", input: "Bump caf\xc3", want: "Bump caf\uFFFD"},
		{
			name:  "bytes that would join into U+009B once the control between them is gone",
			input: "Bump \xc2\x00\x9b31mfoo",
			want:  "Bump \uFFFD\uFFFD31mfoo",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := Sanitize(tt.input); got != tt.want {
				t.Fatalf("Sanitize() = %q, want %q", got, tt.want)
			}
		})
	}
}

// Many of these characters have bytes from 0x80 to 0x9F in their UTF-8 encoding.
func TestSanitizeKeepsOtherUTF8Text(t *testing.T) {
	t.Parallel()

	for _, input := range []string{
		"🛠️ 👩‍💻 ✅ 🔴",
		"À É Û café naïve",
		"更新 依存関係 업데이트",
		"already replaced: \uFFFD",
	} {
		if got := Sanitize(input); got != input {
			t.Errorf("Sanitize() = %q, want unchanged %q", got, input)
		}
	}
}

func TestSanitizeReturnsUnchangedStringWhenNothingToStrip(t *testing.T) {
	t.Parallel()

	input := "clean string with\ttab\nand newline"
	if got := Sanitize(input); got != input {
		t.Fatalf("Sanitize() = %q, want unchanged %q", got, input)
	}
}

func TestSanitizeEmptyString(t *testing.T) {
	t.Parallel()

	if got := Sanitize(""); got != "" {
		t.Fatalf("Sanitize(\"\") = %q, want empty string", got)
	}
}
