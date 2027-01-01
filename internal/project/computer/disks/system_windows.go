package disks

import "golang.org/x/sys/windows"

func volumes() []volume { return nil }

// Size reads the space available to this user on the project's volume.
func Size(folder string) (total, free uint64, known bool) {
	path, err := windows.UTF16PtrFromString(folder)
	if err != nil || windows.GetDiskFreeSpaceEx(path, &free, &total, nil) != nil || total == 0 || free > total {
		return 0, 0, false
	}
	return total, free, true
}
