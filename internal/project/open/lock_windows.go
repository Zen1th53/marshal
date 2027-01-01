package opennode

import (
	"os"

	"golang.org/x/sys/windows"
)

// lock waits until no other handle holds the file. The system lets go of it
// when a program ends, however it ends. The file itself stays.
func lock(path string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{OffsetHigh: 1})
	if err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
