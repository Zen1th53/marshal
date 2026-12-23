//go:build unix

package worktree

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A checkout that never ends is cut off a while after a Stop, and the task can
// start again.
func TestStopEndsACreationThatHangs(t *testing.T) {
	previous := stopGrace
	stopGrace = 300 * time.Millisecond
	t.Cleanup(func() { stopGrace = previous })
	c := newCutStart(t)
	// Git reads this file before it writes the first one, and waits for ever.
	attributes := filepath.Join(c.repo, ".git", "info", "attributes")
	if err := os.MkdirAll(filepath.Dir(attributes), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(attributes, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	go func() {
		_, err := c.manager.Prepare(ctx, c.request)
		done <- err
	}()
	wait := func(what string, ready func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !ready(); time.Sleep(2 * time.Millisecond) {
			select {
			case err := <-done:
				t.Fatalf("the creation ended before %s: %v", what, err)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("no %s", what)
			}
		}
	}
	// A pipe can be opened for writing only while somebody reads it.
	var hung *os.File
	wait("checkout that hangs", func() bool {
		hung, _ = os.OpenFile(attributes, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		return hung != nil
	})
	defer hung.Close()

	stopped := time.Now()
	stop()
	// Git takes its unfinished folder away when it is ended.
	wait("end after the Stop", func() bool { _, err := os.Lstat(c.target); return os.IsNotExist(err) })
	if took := time.Since(stopped); took < stopGrace {
		t.Errorf("the creation was cut off %s after the Stop, before its time", took)
	}
	// Its helper ends when the file does.
	if err := os.Remove(attributes); err != nil {
		t.Fatal(err)
	}
	_ = hung.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a checkout that was cut off is called complete")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the stopped creation does not return")
	}
	c.ready(c.manager.Prepare(t.Context(), c.request))
}
