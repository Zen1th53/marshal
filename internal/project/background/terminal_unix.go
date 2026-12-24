//go:build darwin || linux

package background

import (
	"os"

	"golang.org/x/sys/unix"
)

// remember returns what brings the terminal back to how it is now. For what is
// no terminal it does nothing.
func remember(in, out *os.File) func() {
	before, err := unix.IoctlGetTermios(int(in.Fd()), getSettings)
	if err != nil {
		return func() {}
	}
	return func() {
		_ = unix.IoctlSetTermios(int(in.Fd()), setSettings, before)
		_, _ = out.WriteString(cleared)
	}
}

// IsTerminal says whether a file is a terminal.
func IsTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), getSettings)
	return err == nil
}
