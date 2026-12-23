//go:build linux

package worker

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
)

// A worker whose output is still held open after it ended is a failure said
// in the owner's words, not in the words of the Go runtime.
func TestOutputHeldOpenIsSaidPlainly(t *testing.T) {
	err := error(outputHeldOpenError{exec.ErrWaitDelay})
	if !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatal("the cause is lost")
	}
	for _, internal := range []string{"WaitDelay", "exec:", "I/O"} {
		if strings.Contains(err.Error(), internal) {
			t.Fatalf("error names %q: %v", internal, err)
		}
	}
}

// A tool that the worker leaves in a session of its own is ended with it, so it
// holds nothing open.
func TestLeftOverToolDoesNotHoldTheOutput(t *testing.T) {
	started := time.Now()
	result, err := New(15*time.Second, 100*time.Millisecond, 1<<20).Run(t.Context(), adapter.Command{
		Path: "/bin/sh", Args: []string{"-c", "setsid sleep 20 &\necho finished"}, Dir: t.TempDir(),
	})
	if err != nil || result.ExitCode != 0 || string(result.Stdout) != "finished\n" {
		t.Fatalf("exit=%d stdout=%q err=%v", result.ExitCode, result.Stdout, err)
	}
	if took := time.Since(started); took > 12*time.Second {
		t.Fatalf("a left-over process held the worker for %s", took)
	}
}

// Somebody the worker did not start can hold its output open past its end. The
// result is then refused, for it may be incomplete.
func TestOutputHeldOpenByAStrangerIsRefused(t *testing.T) {
	dir := t.TempDir()
	type run struct {
		result adapter.ProcessResult
		err    error
	}
	done := make(chan run, 1)
	go func() {
		result, err := New(30*time.Second, 100*time.Millisecond, 1<<20).Run(t.Context(), adapter.Command{
			Path: "/bin/sh", Args: []string{"-c", "touch ready; while [ ! -e go ]; do sleep 0.02; done; echo finished"}, Dir: dir,
		})
		done <- run{result, err}
	}()
	var held *os.File
	for deadline := time.Now().Add(20 * time.Second); held == nil; time.Sleep(5 * time.Millisecond) {
		held = outputOfWorkerIn(t, dir)
		select {
		case r := <-done:
			t.Fatalf("the worker ended early: %+v", r)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("no output of the worker to hold open")
		}
	}
	defer held.Close()
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if !errors.Is(r.err, exec.ErrWaitDelay) || !strings.Contains(r.err.Error(), "its output stayed open") || len(r.result.Stdout) != 0 {
			t.Fatalf("stdout=%q err=%v", r.result.Stdout, r.err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the open output holds the worker")
	}
}

// outputOfWorkerIn opens the output of the worker that runs in dir, once it
// runs. The worker may have a process number of its own in a sandbox, so it is
// found by its folder.
func outputOfWorkerIn(t *testing.T, dir string) *os.File {
	t.Helper()
	want, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ready")); err != nil {
		return nil
	}
	processes, err := filepath.Glob("/proc/[0-9]*")
	if err != nil {
		t.Fatal(err)
	}
	for _, process := range processes {
		if cwd, err := os.Stat(process + "/cwd"); err != nil || !os.SameFile(cwd, want) {
			continue
		}
		if out, err := os.OpenFile(process+"/fd/1", os.O_WRONLY, 0); err == nil {
			return out
		}
	}
	return nil
}
