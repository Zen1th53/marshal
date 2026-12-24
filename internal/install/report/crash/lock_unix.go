//go:build unix

package crash

import (
	"os"
	"syscall"
)

// lock takes the file for this program, or fails when another one that is still
// running has it. It ends with the program.
func lock(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
