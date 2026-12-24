//go:build unix

package background

import (
	"errors"
	"os"
	"syscall"
)

// hold locks a file until it is closed; free is false when somebody has it.
func hold(f *os.File) (free bool, err error) {
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}
