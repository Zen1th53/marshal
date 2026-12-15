package driver

import "golang.org/x/sys/unix"

// macOS cp -c can fall back to copying across volumes or on non-APFS media.
func dependencyCloneArgs(src, parent string) []string {
	var a, b unix.Statfs_t
	if unix.Statfs(src, &a) == nil && unix.Statfs(parent, &b) == nil && a.Fsid == b.Fsid && unix.ByteSliceToString(a.Fstypename[:]) == "apfs" {
		return []string{"-c", "-R"}
	}
	return nil
}
