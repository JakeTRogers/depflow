package progress

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestFromCount(t *testing.T) {
	t.Parallel()

	for count, want := range map[int]Verbosity{-1: Quiet, 0: Quiet, 1: Verbose, 2: Debug, 3: Debug, 10: Debug} {
		if got := FromCount(count); got != want {
			t.Errorf("FromCount(%d) = %d, want %d", count, got, want)
		}
	}
}

func TestNewLoggerWritesTheLogOnlyForDebug(t *testing.T) {
	t.Parallel()

	for verbosity, want := range map[Verbosity]string{
		Quiet:   "",
		Verbose: "",
		Debug:   "level=DEBUG msg=detail\nlevel=INFO msg=step\nlevel=WARN msg=warning\n",
	} {
		var out bytes.Buffer
		log := NewLogger(&out, verbosity)
		log.Debug("detail")
		log.Info("step")
		log.Warn("warning")

		if got := regexp.MustCompile(`(?m)^time=\S+ `).ReplaceAllString(out.String(), ""); got != want {
			t.Errorf("log at verbosity %d = %q, want %q", verbosity, got, want)
		}
	}
}

func TestTrackerLifecycle(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	tr := NewTracker(&buf, 3)

	tr.SetStatus("step 1")
	tr.Increment()
	tr.SetStatus("step 2")
	tr.Increment()
	tr.SetStatus("done")
	tr.Increment()

	tr.Stop()
	// calling Stop again should not panic
	tr.Stop()
}

func TestTrackerAboveWritesStraightToAStreamWithoutABar(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "run.log")
	out, err := os.Create(path)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	t.Cleanup(func() { _ = out.Close() })
	assertLog := func(when, want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if string(got) != want {
			t.Fatalf("output %s = %q, want %q", when, got, want)
		}
	}

	tr := NewTracker(out, 1)
	if _, err := io.WriteString(tr.Above(out), "test line\n"); err != nil {
		t.Fatalf("Above().Write() error = %v", err)
	}
	assertLog("while the tracker runs", "test line\n")

	tr.SetStatus("working")
	tr.Increment()
	tr.Stop()
	assertLog("after Stop, without a progress bar", "test line\n")
}
