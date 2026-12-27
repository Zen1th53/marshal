package opennode

import "golang.org/x/sys/unix"

func numbers(folder string) (number uint64, made int64) {
	const want = unix.STATX_INO | unix.STATX_BTIME
	var s unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, folder, 0, want, &s) != nil || s.Mask&want != want {
		return 0, 0
	}
	return s.Ino, s.Btime.Sec*1e9 + int64(s.Btime.Nsec)
}
