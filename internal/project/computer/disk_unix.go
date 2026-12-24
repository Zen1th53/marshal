//go:build darwin || linux

package computer

import "syscall"

// diskOf is the size of the disk with this folder, and what a user without
// special rights can still write on it.
func diskOf(folder string) (total, free uint64, known bool) {
	var s syscall.Statfs_t
	if syscall.Statfs(folder, &s) != nil || s.Blocks == 0 {
		return 0, 0, false
	}
	return s.Blocks * uint64(s.Bsize), s.Bavail * uint64(s.Bsize), true
}
