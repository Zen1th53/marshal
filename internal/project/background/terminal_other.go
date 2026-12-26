//go:build !darwin && !linux

package background

import "os"

func remember(_, _ *os.File) func() { return func() {} }

// IsTerminal says whether a file is a terminal.
func IsTerminal(*os.File) bool { return false }
