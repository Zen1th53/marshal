//go:build unix

package acpadapter

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

const lockPoll = 100 * time.Millisecond

// lockFile waits for an exclusive lock on path, which it creates.
func lockFile(path string) (func(), error) { return waitLock(context.Background(), path) }

// waitLock is lockFile until ctx ends.
func waitLock(ctx context.Context, path string) (func(), error) {
	for {
		unlock, busy, err := tryLock(path)
		if !busy {
			return unlock, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}

// tryLock takes the lock only if nobody holds it.
func tryLock(path string) (unlock func(), busy bool, err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	return flock(file, syscall.LOCK_EX)
}

// holdFolder marks a version folder as in use, together with every other
// process that uses it.
func holdFolder(dir string) (release func(), busy bool, err error) {
	return lockFolder(dir, syscall.LOCK_SH)
}

// claimFolder succeeds only when nobody uses the version folder.
func claimFolder(dir string) (release func(), busy bool, err error) {
	return lockFolder(dir, syscall.LOCK_EX)
}

func lockFolder(dir string, how int) (func(), bool, error) {
	file, err := os.Open(dir)
	if err != nil {
		return nil, false, err
	}
	return flock(file, how)
}

func flock(file *os.File, how int) (func(), bool, error) {
	for {
		err := syscall.Flock(int(file.Fd()), how|syscall.LOCK_NB)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			file.Close()
			return nil, errors.Is(err, syscall.EWOULDBLOCK), err
		}
		return func() { file.Close() }, false, nil // closing gives the lock back
	}
}
