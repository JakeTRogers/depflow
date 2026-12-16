package status

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// TestLineStartsWithItsMarker pins every Marker: what it looks like in plain text, and between the
// escape sequences of its color.
func TestLineStartsWithItsMarker(t *testing.T) {
	t.Parallel()

	const red, green, yellow, blue = "\x1b[31m", "\x1b[32m", "\x1b[33m", "\x1b[34m"
	tests := []struct {
		name   string
		marker Marker
		want   string
		color  string
	}{
		{name: "Merged", marker: Merged, want: "✅ text", color: green},
		{name: "PlanWritten", marker: PlanWritten, want: "📝 text", color: green},
		{name: "Configured", marker: Configured, want: "🔧 text", color: green},
		{name: "Deferred", marker: Deferred, want: "⏳ text", color: yellow},
		{name: "LeftOut", marker: LeftOut, want: "⚪ text", color: yellow},
		{name: "Warning", marker: Warning, want: "⚠️ text", color: yellow},
		{name: "Failed", marker: Failed, want: "🔴 text", color: red},
		{name: "Started", marker: Started, want: "🔄 text", color: blue},
		{name: "DryRun", marker: DryRun, want: "🔵 text", color: blue},
		{name: "Summary", marker: Summary, want: "📊 text", color: blue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.marker.Line("text", false); got != tt.want {
				t.Errorf("Line() without color = %q, want %q", got, tt.want)
			}
			if got, want := tt.marker.Line("text", true), tt.color+tt.want+"\x1b[0m"; got != want {
				t.Errorf("Line() in color = %q, want %q", got, want)
			}
		})
	}
}

func TestLineOverSeveralLinesIsMarkedOnceAndColoredThroughout(t *testing.T) {
	t.Parallel()

	const text = "Error: two failed:\nacme/tool: boom\n\nacme/other: bang"
	if got, want := Failed.Line(text, false), "🔴 "+text; got != want {
		t.Errorf("Line() without color = %q, want %q", got, want)
	}
	want := "\x1b[31m🔴 Error: two failed:\x1b[0m\n\x1b[31macme/tool: boom\x1b[0m\n\n\x1b[31macme/other: bang\x1b[0m"
	if got := Failed.Line(text, true); got != want {
		t.Errorf("Line() in color = %q, want %q", got, want)
	}
}

func TestIsTerminal(t *testing.T) {
	t.Parallel()

	file, err := os.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	pipeOut, pipeIn, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pipeOut.Close(), pipeIn.Close() }()
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()

	for name, w := range map[string]io.Writer{"a buffer": &bytes.Buffer{}, "a file": file, "a pipe": pipeIn, "the null device": null} {
		if IsTerminal(w) {
			t.Errorf("IsTerminal() of %s = true, want false", name)
		}
	}

	terminal, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal to test with: %v", err)
	}
	defer func() { _ = terminal.Close() }()
	if !IsTerminal(terminal) {
		t.Error("IsTerminal() of a pseudo-terminal = false, want true")
	}
}
