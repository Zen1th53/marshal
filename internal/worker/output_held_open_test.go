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
	dir := t.TempDir()
	script := filepath.Join(dir, "codex")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsetsid sleep 20 &\necho finished\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	result, err := New(15*time.Second, 100*time.Millisecond, 1<<20).Run(t.Context(), adapter.Command{Path: script})
	if time.Since(started) > 12*time.Second {
		t.Fatalf("a left-over process held the worker for %s", time.Since(started))
	}
	if err != nil && !strings.Contains(err.Error(), "its output stayed open") {
		t.Fatalf("left-over output: %v", err)
	}
	t.Logf("left-over process: err=%v exit=%d", err, result.ExitCode)
}
