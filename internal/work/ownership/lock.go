//go:build unix

package ownership

import (
	"os"
	"syscall"
)

// Lock serializes admission and delivery across Marshals on this project.
// The directory itself is stable across restarts and needs no lock file.
func Lock(project string) (func(), error) {
	dir, err := os.Open(project)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		dir.Close()
		return nil, err
	}
	return func() { dir.Close() }, nil
}
