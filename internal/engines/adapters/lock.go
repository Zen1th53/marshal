//go:build unix

package adapters

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

const lockPoll = 100 * time.Millisecond

// lock waits until this Marshal alone holds the file, which it creates.
func lock(ctx context.Context, path string) (unlock func(), err error) {
	for {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if unlock, err = flock(file, syscall.LOCK_EX); !errors.Is(err, syscall.EWOULDBLOCK) {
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
	file, err := os.Open(folder)
	if err != nil {
		return nil, err
	}
	how := syscall.LOCK_EX
	if together {
		how = syscall.LOCK_SH
	}
	return flock(file, how)
}

func flock(file *os.File, how int) (func(), error) {
	for {
		err := syscall.Flock(int(file.Fd()), how|syscall.LOCK_NB)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			file.Close()
			return nil, err
		}
		return func() { file.Close() }, nil // closing gives the lock back
	}
}
