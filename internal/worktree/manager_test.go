package worktree

import (
	"context"
	"errors"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

func TestPrepareCreatesTaskBranchAtExactBase(t *testing.T) {
	repo := testgit.New(t)
	root := filepath.Join(repo.Path(), statepath.DirName, "worktrees")
	manager := New(repo.Path(), root)
	request := model.WorktreeRequest{
		TaskID: "TASK-001", Branch: "agent/task-001-local", BaseCommit: repo.HEAD(t),
	}
	got, err := manager.Prepare(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if got.TaskID != request.TaskID || got.Branch != request.Branch || got.HEAD != request.BaseCommit {
		t.Fatalf("worktree = %#v", got)
	}
	if got.Path != filepath.Join(root, "TASK-001") {
		t.Fatalf("path = %q", got.Path)
	}
	again, err := manager.Prepare(context.Background(), request)
	if err != nil {
		t.Fatalf("idempotent Prepare: %v", err)
	}
	if again != got {
		t.Fatalf("second worktree = %#v, want %#v", again, got)
	}
}

func TestPrepareRejectsBranchCollision(t *testing.T) {
	repo := testgit.New(t)
	manager := New(repo.Path(), filepath.Join(repo.Path(), statepath.DirName, "worktrees"))
	base := repo.HEAD(t)
	if _, err := manager.Prepare(context.Background(), model.WorktreeRequest{
		TaskID: "TASK-001", Branch: "agent/shared", BaseCommit: base,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Prepare(context.Background(), model.WorktreeRequest{
		TaskID: "TASK-002", Branch: "agent/shared", BaseCommit: base,
	}); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("collision error = %v", err)
	}
}

func TestDirtyTaskWorktreeIsNeverDestroyed(t *testing.T) {
	repo := testgit.New(t)
	manager := New(repo.Path(), filepath.Join(repo.Path(), statepath.DirName, "worktrees"))
	worktree, err := manager.Prepare(context.Background(), model.WorktreeRequest{
		TaskID: "TASK-001", Branch: "agent/task-001", BaseCommit: repo.HEAD(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(worktree.Path, "user.txt")
	if err := os.WriteFile(userFile, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := manager.Remove(context.Background(), worktree); !errors.Is(err, model.ErrDirtyWorktree) {
		t.Fatalf("remove error = %v", err)
	}
	if data, err := os.ReadFile(userFile); err != nil || string(data) != "keep" {
		t.Fatalf("dirty data changed: data=%q err=%v", data, err)
	}
	if state, err := manager.Inspect(context.Background(), worktree.Path); err != nil || !state.Dirty {
		t.Fatalf("inspect dirty state = %#v, err=%v", state, err)
	}
}

func TestPreparePreservesUnexpectedTargetDirectory(t *testing.T) {
	repo := testgit.New(t)
	root := filepath.Join(repo.Path(), statepath.DirName, "worktrees")
	target := filepath.Join(root, "TASK-001")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(target, "unknown")
	if err := os.WriteFile(marker, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager := New(repo.Path(), root)
	_, err := manager.Prepare(context.Background(), model.WorktreeRequest{
		TaskID: "TASK-001", Branch: "agent/task-001", BaseCommit: repo.HEAD(t),
	})
	if !errors.Is(err, model.ErrConflict) {
		t.Fatalf("error = %v", err)
	}
	if data, readErr := os.ReadFile(marker); readErr != nil || string(data) != "preserve" {
		t.Fatalf("unexpected target changed: data=%q err=%v", data, readErr)
	}
}

func TestRetireInterruptedRequiresCleanCheckoutAndExitProof(t *testing.T) {
	repo := testgit.New(t)
	manager := New(repo.Path(), filepath.Join(repo.Path(), statepath.DirName, "worktrees"))
	request := model.WorktreeRequest{TaskID: "TASK-interrupted", Branch: "agent/interrupted", BaseCommit: repo.HEAD(t)}
	tree, err := manager.Prepare(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		result, err := manager.git(t.Context(), dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	git(tree.Path, "commit", "--allow-empty", "-m", "interrupted tip")
	tip := git(tree.Path, "rev-parse", "HEAD")
	if kept, err := manager.RetireInterrupted(t.Context(), request, false); err != nil || kept != tree.Path {
		t.Fatalf("clean checkout without exit proof = %q, %v", kept, err)
	}
	ignore := filepath.Join(repo.Path(), ".git", "info", "exclude")
	if err := os.WriteFile(ignore, []byte("interrupted.log\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(tree.Path, "interrupted.log")
	if err := os.WriteFile(file, []byte("work"), 0600); err != nil {
		t.Fatal(err)
	}
	if kept, err := manager.RetireInterrupted(t.Context(), request, true); err != nil || kept != tree.Path {
		t.Fatalf("checkout with ignored work = %q, %v", kept, err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if kept, err := manager.RetireInterrupted(t.Context(), request, true); err != nil || kept != "" {
		t.Fatalf("clean checkout after proven exit = %q, %v", kept, err)
	}
	if _, err := os.Stat(tree.Path); !os.IsNotExist(err) {
		t.Fatalf("clean checkout was not retired: %v", err)
	}
	if got := git(repo.Path(), "rev-parse", "refs/marshal-recovery/"+request.Branch+"/"+tip); got != tip {
		t.Fatalf("recovery ref = %q, want %q", got, tip)
	}
}

func TestVerifyReplayAfterApproval(t *testing.T) {
	repo := testgit.New(t)
	m := New(repo.Path(), filepath.Join(repo.Path(), statepath.DirName, "worktrees"))
	ctx := t.Context()
	base := repo.HEAD(t)
	if err := os.WriteFile(filepath.Join(repo.Path(), "new.txt"), []byte("prior work"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.git(ctx, repo.Path(), "add", "new.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.git(ctx, repo.Path(), "commit", "-m", "prior work"); err != nil {
		t.Fatal(err)
	}
	replay := Replay{Base: base, Result: repo.HEAD(t), Onto: base}
	tree, err := m.Prepare(ctx, model.WorktreeRequest{TaskID: "TASK-001", Branch: "retry", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.ApplyReplay(ctx, tree.Path, replay); err != nil {
		t.Fatal(err)
	}
	if err = m.VerifyReplay(ctx, tree.Path, replay); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(tree.Path, "new.txt"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = m.VerifyReplay(ctx, tree.Path, replay); err == nil {
		t.Fatal("accepted edits after replay")
	}
	if _, err = m.git(ctx, tree.Path, "add", "new.txt"); err != nil {
		t.Fatal(err)
	}
	if err = m.VerifyReplay(ctx, tree.Path, replay); err == nil {
		t.Fatal("accepted a different staged tree")
	}
}
