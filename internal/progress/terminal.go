package progress

import (
	"io"
	"os"

	"github.com/vbauerster/cupwriter"
)

// sameTerminal reports whether stream is a terminal, and the same one as bar, the terminal that the
// progress bar is on.
func sameTerminal(bar, stream io.Writer) bool {
	barFile, barOK := bar.(*os.File)
	streamFile, streamOK := stream.(*os.File)
	// On Windows, SameFile can't tell a console from a pipe, so it is no check for a terminal.
	if !barOK || !streamOK || !cupwriter.New(streamFile, false).IsTerminal() {
		return false
	}

	barInfo, barErr := barFile.Stat()
	streamInfo, streamErr := streamFile.Stat()
	if barErr != nil || streamErr != nil || os.SameFile(barInfo, streamInfo) {
		return true
	}
	// /dev/tty is a second name for the terminal of the process, and doesn't say for which one. It
	// counts as the same, since the bar would erase lines that reach its terminal directly.
	tty, err := os.Stat("/dev/tty")
	return err == nil && (os.SameFile(tty, barInfo) || os.SameFile(tty, streamInfo))
}
