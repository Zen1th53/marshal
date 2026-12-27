package opennode

import "syscall"

func numbers(folder string) (number uint64, made int64) {
	var s syscall.Stat_t
	if syscall.Stat(folder, &s) != nil {
		return 0, 0
	}
	return s.Ino, s.Birthtimespec.Nano()
}
