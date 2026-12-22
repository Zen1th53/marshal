package driver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A check cancelled while Git is still creating its checkout must not leave
// the checkout registered in the repository.
func TestCheckCancelledDuringCheckoutLeavesNoWorktree(t *testing.T) {
	_, wt := newTask(t)
	run(t, wt, "git", "config", "maintenance.auto", "false")
	for i := range 3000 {
		if err := os.WriteFile(filepath.Join(wt, "file"+strconv.Itoa(i)), []byte("x\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run(t, wt, "git", "add", ".")
	run(t, wt, "git", "commit", "-qm", "many files")
	head := run(t, wt, "git", "rev-parse", "HEAD")
	common := run(t, wt, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	entry := filepath.Join(common, "worktrees", "tree")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan marshal.CommandRecord, 1)
	go func() { done <- RunCheck(ctx, wt, head, "true", time.Minute) }()
	for {
		// Git holds this file from the entry's creation until the checkout is complete.
		if _, err := os.Stat(filepath.Join(entry, "locked")); err == nil {
			break
		}
		select {
		case rec := <-done:
			t.Fatalf("the check ended before its checkout was seen: %+v", rec)
		default:
		}
	}
	cancel()
	if rec := <-done; rec.ExitCode == 0 {
		t.Fatalf("a cancelled check passed: %+v", rec)
	}
	if _, err := os.Stat(entry); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the cancelled check's checkout is still registered: %v", err)
	}
}
