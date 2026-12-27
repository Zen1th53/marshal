//go:build darwin || linux

package settings

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Use independent open files so that contention reaches the operating system.
func TestFileLock(t *testing.T) {
	p := newPage(t)
	path := filepath.Join(t.TempDir(), "settings.lock")
	open := func() *os.File {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		p.must(err)
		t.Cleanup(func() { f.Close() })
		return f
	}
	first, second := open(), open()
	p.needs.LockEngines = func() (func(), error) {
		fd := int(second.Fd())
		if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return nil, err
		}
		return func() { p.must(syscall.Flock(fd, syscall.LOCK_UN)) }, nil
	}
	p.restart()
	fd := int(first.Fd())
	p.must(syscall.Flock(fd, syscall.LOCK_EX))
	err := p.h.Set(t.Context(), "workers", "workers/claude")
	plainFailure(t, err)
	if !errors.Is(err, syscall.EWOULDBLOCK) || len(p.user) != 0 {
		t.Fatal("contended change was not refused")
	}
	p.must(syscall.Flock(fd, syscall.LOCK_UN))
	p.must(p.h.Set(t.Context(), "workers", "workers/claude"))
	p.must(syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB))
	p.restart()
	if p.values().Workers.Engine != "claude" {
		t.Fatal("retry was lost")
	}
}
