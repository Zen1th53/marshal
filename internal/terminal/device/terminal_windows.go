package device

import (
	"fmt"
	"os"

	"golang.org/x/term"
)

// Open leaves the console in its original mode. The Web window remains available.
func Open(in, out *os.File) (*Device, error) {
	if term.IsTerminal(int(out.Fd())) {
		fmt.Fprintln(out, "The terminal window is unavailable on Windows.")
	}
	return nil, ErrNoTerminal
}
