//go:build unix && !governed

package driver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A check that ignores the polite signal still ends when it is stopped, with
// the processes it started, and leaves no checkout.
func TestStoppedCheckThatIgnoresTheSignalEnds(t *testing.T) {
	_, wt := newTask(t)
	head := run(t, wt, "git", "rev-parse", "HEAD")
	common := run(t, wt, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	beat := filepath.Join(t.TempDir(), "beat")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan marshal.CommandRecord, 1)
	command := "trap '' TERM; (trap '' TERM; while :; do echo x >> '" + beat + "'; sleep 0.05; done) & while :; do sleep 0.05; done"
	go func() { done <- RunCheck(ctx, wt, head, command, 5*time.Minute) }()
	size := func() int64 {
		info, err := os.Stat(beat)
		if err != nil {
			return 0
		}
		return info.Size()
	}
	for deadline := time.Now().Add(time.Minute); size() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the check did not start")
		}
	}
	cancel()
	select {
	case rec := <-done:
		if rec.ExitCode == 0 {
			t.Fatalf("a stopped check passed: %+v", rec)
		}
	case <-time.After(time.Minute):
		t.Fatal("the check goes on after it was stopped")
	}
	last := size()
	time.Sleep(300 * time.Millisecond) // six beats of a process that still runs
	if now := size(); now != last {
		t.Errorf("a process of the check still runs: %d, then %d bytes", last, now)
	}
	entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "tree") {
			t.Errorf("the checkout %s is still registered", e.Name())
		}
	}
}
