package disks

import (
	"os"
	"syscall"
)

func volumes() []volume {
	data, _ := os.ReadFile("/proc/self/mounts")
	return fromMounts(string(data))
}

func size(place string) (total, free uint64, known bool) {
	var s syscall.Statfs_t
	if syscall.Statfs(place, &s) != nil || s.Blocks == 0 {
		return 0, 0, false
	}
	return s.Blocks * uint64(s.Bsize), s.Bavail * uint64(s.Bsize), true
}
