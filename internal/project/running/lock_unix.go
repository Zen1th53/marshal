//go:build unix

package running

import (
	"os"
	"syscall"
)

// hold locks a file until it is closed or the program ends.
func hold(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }

// held reports whether somebody holds it. When it cannot be told, the file is
// taken for held, so that it is not removed.
func held(f *os.File) bool {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	return err != nil
}
