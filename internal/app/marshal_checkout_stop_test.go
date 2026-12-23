package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// A stop while a clean task checkout moves to its new base leaves it whole: at
// that base, with nothing changed.
func TestStopLeavesATaskCheckoutWhole(t *testing.T) {
	repo := diffTestRepo(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := gitMarshal(t.Context(), dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	base, trunk := git(repo, "rev-parse", "HEAD"), git(repo, "symbolic-ref", "--short", "HEAD")
	root := t.TempDir()
	wt := worktree.New(repo, root)
	tree, err := wt.Prepare(t.Context(), model.WorktreeRequest{TaskID: "TASK-stop", Branch: "task-stop", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	dir := tree.Path
	for i := range 1500 {
		if err := os.WriteFile(filepath.Join(repo, fmt.Sprintf("file-%d.txt", i)), []byte("synthetic\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	diffTestGit(t, repo, "add", "-A")
	diffTestGit(t, repo, "commit", "-q", "-m", "many files")
	target := git(repo, "rev-parse", trunk)

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go func() { // as soon as Git writes the first file
		for ctx.Err() == nil {
			if found, _ := filepath.Glob(filepath.Join(dir, "file-*")); len(found) > 0 {
				stop()
			}
			time.Sleep(time.Millisecond)
		}
	}()
	if err := advanceCleanUnusedTaskWorktree(ctx, wt, repo, dir, "task-stop", base, base, target, false); err != nil {
		t.Fatal(err)
	}
	if head, status := git(dir, "rev-parse", "HEAD"), git(dir, "status", "--porcelain"); head != target || status != "" {
		t.Fatalf("head %s, want %s; status %.200q", head, target, status)
	}
}
