package execution

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

// A Stop while Git checks a workspace out ends the start. It must not hand out
// a plain copy that the task would then keep.
func TestStopDuringCheckoutNeverLeavesAPlainCopy(t *testing.T) {
	repo := testgit.New(t)
	for i := range 1500 {
		if err := os.WriteFile(filepath.Join(repo.Path(), fmt.Sprintf("f%d.txt", i)), []byte("content\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "files"}} {
		cmd, err := hostgit.Command(t.Context(), repo.Path(), args...)
		if err != nil {
			t.Fatal(err)
		}
		if args[0] == "commit" {
			cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid")
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	wm, err := NewWorktreeManager(repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	stopped := 0
	for i := range 20 {
		task := fmt.Sprintf("task-%d", i)
		ctx, cancel := context.WithTimeout(t.Context(), time.Duration(i*8)*time.Millisecond)
		path, err := wm.PrepareWorktree(ctx, task, "run-1")
		cancel()
		if err != nil {
			stopped++
			if path, err = wm.PrepareWorktree(t.Context(), task, "run-1"); err != nil {
				t.Fatalf("the task cannot start after a Stop: %v", err)
			}
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err != nil {
			t.Fatalf("after %d ms the workspace is a plain copy: %v", i*8, err)
		}
	}
	if stopped == 0 {
		t.Skip("no Stop met a checkout on this machine")
	}
}
