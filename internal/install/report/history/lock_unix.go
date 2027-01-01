//go:build !windows

package history

import (
	"os"
	"syscall"
)

func lockExclusive(f *os.File) error        { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }
func openLock(dir string) (*os.File, error) { return os.Open(dir) }
