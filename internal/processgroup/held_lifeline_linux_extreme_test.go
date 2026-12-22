//go:build !governed && linux

package processgroup

import (
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// A released worker belongs to the process, not to the thread that started
// it, and ends when the lifeline closes.
func TestHeldWorkerFollowsItsLifeline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cmd := roleCommand("worker", dir)
	release, cleanup, err := WrapHeld(cmd)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan error)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends with the goroutine
		started <- cmd.Start()
	}()
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	roleRecord(dir, "supervisor", cmd.Process.Pid)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { cleanup(); <-done })
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if err := release(); err == nil {
		t.Error("a second release was accepted")
	}
	tree := readTree(t, dir)
	runtime.GC()
	time.Sleep(300 * time.Millisecond)
	wantRunning(t, tree.all()...)
	cleanup()
	waitGoneRefs(t, tree.all()...)
}

func TestHeldWorkerNeverStartsWithoutRelease(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	_, cleanup, err := WrapHeld(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	cleanup()
	if err := cmd.Wait(); err == nil || cmd.ProcessState.ExitCode() != 125 {
		t.Fatalf("closed gate ended with %v", err)
	}
}
