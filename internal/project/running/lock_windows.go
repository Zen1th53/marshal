package running

import (
	"os"

	"golang.org/x/sys/windows"
)

// hold locks a file until it is closed or the program ends.
func hold(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{OffsetHigh: 1})
}

// held reports whether somebody holds it. When it cannot be told, the file is
// taken for held, so that it is not removed.
func held(f *os.File) bool {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{OffsetHigh: 1})
	return err != nil
}

// Lock holds a stable file until release. Shared users can work together
// between restores. The file itself must never be removed on release.
func Lock(path string, shared bool) (release func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	mode := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if shared {
		mode = 0
	}
	err = windows.LockFileEx(windows.Handle(f.Fd()), mode|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{OffsetHigh: 1})
	if err != nil {
		f.Close()
		if err == windows.ERROR_LOCK_VIOLATION {
			return nil, ErrBusy
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}
