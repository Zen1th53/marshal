//go:build !darwin && !linux

package background

import "os"

func remember(_, _ *os.File) func() { return func() {} }
