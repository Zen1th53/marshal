//go:build external

package work

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLeftoversAndBring(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.git("checkout", "-q", "-b", "mine/own")
	put(t, b.repo, "own.txt", "own\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "By hand")
	b.git("checkout", "-q", "trunk")
	if all, err := b.Branches(ctx); err != nil || len(all) != 1 || all[0].Name != "mine/own" || all[0].Ahead != 1 {
		t.Fatalf("%+v %v", all, err)
	}
	own, err := b.Bring(ctx, "mine/own")
	if err != nil || own.Task.Title != "By hand" || own.Added != 1 {
		t.Fatalf("%+v %v", own, err)
	}
	if _, err := b.Bring(ctx, "mine/own"); err == nil {
		t.Error("brought in twice")
	}
	if _, err := b.Accept(ctx, own.ID); err != nil || read(b.repo, "own.txt") != "own\n" {
		t.Errorf("%v", err)
	}

	merged, open := b.build("Say hello"), Run{}
	b.Accept(ctx, merged.ID)
	b.play.write = func(folder string) { put(t, folder, "other.txt", "o\n") }
	open = b.build("Other")
	k, _ := b.load(open.ID)
	all, err := b.Leftovers(ctx)
	if err != nil || len(all) != 2 || all[0].ID != open.ID || !all[0].Folder || all[0].Size == 0 || !all[0].Commits || !all[1].Merged || all[1].Folder {
		t.Fatalf("%+v %v", all, err)
	}
	ids := []string{open.ID, merged.ID, own.ID}
	put(t, k.Path, "late.txt", "late\n")
	done, err := b.RemoveLeftovers(ctx, ids, true, false)
	if err != nil || done.Folders != 0 || done.Branches != 1 || len(done.Kept) != 1 || read(k.Path, "late.txt") == "" {
		t.Errorf("%+v %v", done, err)
	}
	os.Remove(filepath.Join(k.Path, "late.txt"))
	if done, _ = b.RemoveLeftovers(ctx, ids, true, false); done.Folders != 1 || done.Branches != 0 || done.Freed == 0 || b.git("show", open.Branch+":other.txt") != "o" {
		t.Errorf("%+v", done)
	}
	if done, _ = b.RemoveLeftovers(ctx, ids, true, true); done.Branches != 1 {
		t.Errorf("%+v", done)
	}
	if b.git("branch", "--format=%(refname:short)") != "mine/own\ntrunk" {
		t.Errorf("%s", b.git("branch"))
	}
}

// Only what a reviewer left counts as a stray, never a folder on a branch: it can
// belong to a worker of another project in the same repository.
func TestStrays(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	k, _ := b.load(b.build("Say hello").ID)
	home := filepath.Dir(k.Path)
	// Marshal's own form of the command: the path, then the commit.
	b.git("worktree", "add", "-q", "-b", "foreign", filepath.Join(home, "foreign"), "HEAD")
	b.git("worktree", "add", "-q", "--detach", filepath.Join(home, "stray"), "HEAD")
	b.git("worktree", "add", "-q", "--detach", filepath.Join(home, "fresh"), "HEAD")
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(filepath.Join(home, "foreign"), old, old)
	os.Chtimes(filepath.Join(home, "stray"), old, old)
	all, err := b.Leftovers(ctx)
	ids := []string{"folder:foreign", "folder:fresh"}
	n := 0
	for _, one := range all {
		if strings.HasPrefix(one.ID, "folder:") {
			ids = append(ids, one.ID)
			n++
		}
	}
	if err != nil || n != 1 || ids[2] != "folder:stray" {
		t.Fatalf("%+v %v", all, err)
	}
	if done, _ := b.RemoveLeftovers(ctx, ids, true, true); done.Folders != 1 || read(filepath.Join(home, "foreign"), "a.txt") == "" || read(filepath.Join(home, "fresh"), "a.txt") == "" {
		t.Errorf("%+v", done)
	}
}
