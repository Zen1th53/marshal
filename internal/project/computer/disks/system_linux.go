package disks

import "os"

func volumes() []volume {
	data, _ := os.ReadFile("/proc/self/mounts")
	return fromMounts(string(data))
}
