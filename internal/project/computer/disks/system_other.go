//go:build !darwin && !linux && !windows

package disks

func volumes() []volume { return nil }

// Size is not known on this system.
func Size(string) (total, free uint64, known bool) { return 0, 0, false }
