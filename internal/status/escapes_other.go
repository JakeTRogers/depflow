//go:build !windows

package status

import "os"

// handlesEscapes reports whether the terminal file handles escape sequences, as every terminal but
// a Windows console does.
func handlesEscapes(*os.File) bool {
	return true
}
