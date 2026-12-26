//go:build unix

package held

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// By reports whether an earlier Marshal has this folder open. It held a lock as
// long as it ran, and the system let go of it however it ended. The question is
// a shared lock that does not wait and is given back at once; no file is made.
func By(folder string) bool {
	f, err := os.Open(filepath.Join(folder, ".marshal", "runtime-owner.lock"))
	if err != nil {
		return false
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	return errors.Is(err, syscall.EWOULDBLOCK)
}
