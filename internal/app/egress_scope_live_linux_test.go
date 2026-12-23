package app

import (
	"path/filepath"
	"syscall"
	"testing"
)

// A run whose proxy is busy for the moment is still there. Taken for a run that
// is over, its request would be refused without the owner.
func TestABusyProxyIsStillLive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.sock")
	listener, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = syscall.Close(listener)
		}
	}()
	if err := syscall.Bind(listener, &syscall.SockaddrUnix{Name: path}); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Listen(listener, 0); err != nil {
		t.Fatal(err)
	}
	full := false
	for range 16 {
		conn, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer syscall.Close(conn)
		if err := syscall.Connect(conn, &syscall.SockaddrUnix{Name: path}); err == syscall.EAGAIN {
			full = true
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if !full {
		t.Fatal("the proxy's queue did not fill")
	}
	if !egressScopeLive(path) {
		t.Fatal("a busy proxy counts as a run that is over")
	}
	closed = true
	if err := syscall.Close(listener); err != nil {
		t.Fatal(err)
	}
	if egressScopeLive(path) {
		t.Fatal("a closed proxy counts as live")
	}
}
