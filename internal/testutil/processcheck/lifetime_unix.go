//go:build unix

package processcheck

import (
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// LifetimePipe observes a fixture across PID namespaces. The fixture opens the
// FIFO for writing, writes one readiness byte, and holds the descriptor until
// it exits. After the readiness byte, EOF means no writer still holds it open.
type LifetimePipe struct {
	Path string
	name string
	fd   int
}

func NewLifetimePipe(t *testing.T, name string) *LifetimePipe {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lifetime")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	return &LifetimePipe{Path: path, name: name, fd: fd}
}

func (p *LifetimePipe) WaitStarted(t *testing.T, timeout time.Duration) {
	t.Helper()
	if !p.wait(t, timeout, 1) {
		t.Fatalf("%s did not signal readiness", p.name)
	}
}

// WaitExited must follow WaitStarted, since a pipe that was never opened by a
// writer also reports EOF.
func (p *LifetimePipe) WaitExited(t *testing.T, timeout time.Duration) {
	t.Helper()
	if !p.wait(t, timeout, 0) {
		t.Fatalf("%s still holds its lifetime pipe open", p.name)
	}
}

func (p *LifetimePipe) wait(t *testing.T, timeout time.Duration, want int) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var b [1]byte
	for {
		n, err := unix.Read(p.fd, b[:])
		if err == nil && n == want {
			return true
		}
		if err != nil && err != unix.EAGAIN && err != unix.EINTR {
			t.Fatalf("read %s lifetime pipe: %v", p.name, err)
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}
