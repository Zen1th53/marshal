//go:build !darwin && !linux

package disks

func volumes() []volume { return nil }

func size(string) (total, free uint64, known bool) { return 0, 0, false }
