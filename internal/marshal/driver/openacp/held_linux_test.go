//go:build linux && !governed

package openacp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// A held worker does nothing before its release, and an aborted one never does.
func TestHeldWorkerWaitsForItsRelease(t *testing.T) {
	t.Parallel()
	a := newAgent(t, "works")
	req := newRequest(t)
	start, err := a.LaunchHeld(t.Context(), req, "openacp-held-1")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(a.wire); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("it ran before its release: %v", err)
	}
	if found, err := driver.HostProcesses().Find("openacp-held-1"); err != nil || len(found) != 1 || found[0] != start.Process {
		t.Fatalf("%+v, %v, want %+v", found, err, start.Process)
	}
	h, err := start.Release()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := a.Wait(t.Context(), h); err != nil || len(out.FilesTouched) != 1 {
		t.Fatalf("%+v, %v", out, err)
	}

	b := newAgent(t, "works")
	req = newRequest(t)
	if start, err = b.LaunchHeld(t.Context(), req, "openacp-held-2"); err != nil {
		t.Fatal(err)
	}
	if err := start.Abort(); err != nil {
		t.Fatal(err)
	}
	if alive, err := driver.HostProcesses().Alive(start.Process); err != nil || alive {
		t.Fatalf("alive %t, %v", alive, err)
	}
	if _, err := os.Stat(filepath.Join(req.Worktree, "real.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("it worked: %v", err)
	}
}
