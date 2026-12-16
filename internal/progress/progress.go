// Package progress draws a run's progress bar, keeps its other output above the bar, and provides
// its log.
package progress

import (
	"io"
	"log/slog"
	"os"
	"sync"

	"github.com/vbauerster/cupwriter"
	"github.com/vbauerster/mpb/v8"
	"github.com/vbauerster/mpb/v8/decor"
)

// Verbosity is how much a run prints about itself.
type Verbosity int

const (
	// Quiet prints what came of each PR.
	Quiet Verbosity = iota
	// Verbose adds the details of the run and each step of a PR, as plain text.
	Verbose
	// Debug adds the debug log, which has the steps and warnings as its records.
	Debug
)

// FromCount converts the number of -v flags to a Verbosity. Any number above two means Debug.
func FromCount(n int) Verbosity {
	return min(max(Verbosity(n), Quiet), Debug)
}

// NewLogger returns the logger of a run at verbosity v. It writes to w only at Debug: below that, a
// run prints its steps and warnings as text instead.
func NewLogger(w io.Writer, v Verbosity) *slog.Logger {
	if v < Debug {
		return slog.New(slog.DiscardHandler)
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

type tracker struct {
	container *mpb.Progress
	bar       *mpb.Bar
	statusBar *mpb.Bar
	// out is what the bar is written to.
	out io.Writer
	// drawn reports whether the bar is on a terminal.
	drawn bool

	mu     sync.Mutex
	status string
	once   sync.Once
}

// Tracker draws the progress of a run, and keeps the run's other output out of its way.
type Tracker interface {
	SetStatus(status string)
	Increment()
	Above(stream io.Writer) io.Writer
	Stop()
}

// NewTracker creates a progress tracker writing to out with the given total. It draws the progress
// bar only when out is a terminal.
func NewTracker(out io.Writer, total int) Tracker {
	console := cupwriter.New(out, false)
	if file, ok := out.(*os.File); ok && console.IsTerminal() {
		console = cupwriter.New(fromLineStart{file}, false)
		console.SetTermFd(int(file.Fd()))
	}
	t := &tracker{drawn: console.IsTerminal()}
	t.container = mpb.New(mpb.WithConsoleWriter(console))
	t.out = out
	t.bar = t.container.AddBar(int64(total),
		mpb.PrependDecorators(
			decor.Name("progress ", decor.WCSyncSpaceR),
			decor.CountersNoUnit("%d / %d", decor.WCSyncWidth),
		),
	)
	t.statusBar = t.container.New(0,
		mpb.NopStyle(),
		mpb.PrependDecorators(
			decor.Any(func(_ decor.Statistics) string {
				t.mu.Lock()
				defer t.mu.Unlock()
				if t.status == "" {
					return ""
				}
				return "  " + t.status
			}),
		),
	)
	return t
}

// fromLineStart starts every write at the beginning of the line. The bar is redrawn from where the
// cursor is, and that is the start of a line only until the terminal prints ^C there on Ctrl+C.
type fromLineStart struct {
	terminal io.Writer
}

func (w fromLineStart) Write(p []byte) (int, error) {
	n, err := w.terminal.Write(append([]byte{'\r'}, p...))
	return max(n-1, 0), err
}

// SetStatus updates the current status text shown on the bar.
func (t *tracker) SetStatus(status string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.status = status
}

// Increment advances the bar by one.
func (t *tracker) Increment() {
	t.bar.Increment()
}

// Above returns the writer for whole lines meant for stream, one of the command's output streams.
// Writing to a terminal that the progress bar is on would break the bar, so there the lines go
// through the bar, which puts them above itself when it next draws, or at Stop at the latest. All
// other lines go straight to stream: through a bar that is never drawn they would be lost, and
// through one on another terminal they would end up there.
func (t *tracker) Above(stream io.Writer) io.Writer {
	if t.drawn && sameTerminal(t.out, stream) {
		return t.container
	}
	return stream
}

// Stop finalizes the progress bar. It is safe to call multiple times.
func (t *tracker) Stop() {
	t.once.Do(func() {
		t.statusBar.Abort(false)
		t.bar.Abort(false)
		t.container.Wait()
	})
}
