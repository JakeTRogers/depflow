package status

import (
	"os"

	"golang.org/x/sys/windows"
)

// handlesEscapes reports whether the console file handles escape sequences, turning that on when it
// is off. An older console cannot, and would print them as they are.
func handlesEscapes(file *os.File) bool {
	console := windows.Handle(file.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(console, &mode); err != nil {
		return false
	}
	const escapes = windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING
	return mode&escapes == escapes || windows.SetConsoleMode(console, mode|escapes) == nil
}
