//go:build !windows

package played

import (
	"os"
	"syscall"
)

func lockExclusive(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func openLock(dir *os.Root) (*os.File, error) { return dir.Open(".") }
