package adapters

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const lockPoll = 100 * time.Millisecond

// lock waits until this Marshal alone holds the file, which it creates.
func lock(ctx context.Context, path string) (unlock func(), err error) {
	for {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if unlock, err = flock(file, windows.LOCKFILE_EXCLUSIVE_LOCK); !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return unlock, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}

// hold marks a version folder as in use, together with every other Marshal that
// uses it. Not together, it succeeds only when nobody uses the folder.
func hold(folder string, together bool) (release func(), err error) {
	file, err := os.OpenFile(folder+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	how := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if together {
		how = 0
	}
	return flock(file, how)
}

func flock(file *os.File, how uint32) (func(), error) {
	if err := windows.LockFileEx(windows.Handle(file.Fd()), how|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{OffsetHigh: 1}); err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}
