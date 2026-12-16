package status

import (
	"io"
	"os"

	"github.com/vbauerster/cupwriter"
)

// IsTerminal reports whether w is a terminal that shows status lines in color. A Windows console
// does so only once it is told to handle escape sequences, so IsTerminal tells it to.
func IsTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && cupwriter.New(file, false).IsTerminal() && handlesEscapes(file)
}
