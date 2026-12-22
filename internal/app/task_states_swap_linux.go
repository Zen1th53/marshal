//go:build linux

package app

import (
	"os"

	"golang.org/x/sys/unix"
)

// replaceTaskStates puts the file name in the place of path in one step. It
// swaps the two and removes the old one: a rename over an existing file makes
// ext4 write the new one out first, while it holds the folder, and everyone
// who lists the state folder then waits for the disk.
func replaceTaskStates(name, path string) error {
	if unix.Renameat2(unix.AT_FDCWD, name, unix.AT_FDCWD, path, unix.RENAME_EXCHANGE) == nil {
		_ = os.Remove(name)
		return nil
	}
	return os.Rename(name, path) // the first write, or a file system without it
}
