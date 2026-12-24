//go:build !darwin && !linux

package computer

func diskOf(string) (total, free uint64, known bool) { return 0, 0, false }
