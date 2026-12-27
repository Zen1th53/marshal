//go:build external

package work

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/work/deliver"
)

// blocked has finished work on the files a.txt, new.txt and gone.txt, and the user has
// changes in no commit in all three, and others that nobody may touch.
func blocked(t *testing.T) (*bench, Run) {
	b := newBench(t)
	put(t, b.repo, "gone.txt", "one\n")
	put(t, b.repo, "b.txt", "one\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "second")
	b.play.write = func(folder string) {
		put(t, folder, "a.txt", "one\ntwo\n")
		put(t, folder, "new.txt", "worker\n")
		put(t, folder, "gone.txt", "two\n")
	}
	r := b.build("Work")
	put(t, b.repo, "a.txt", "mine\n")
	put(t, b.repo, "new.txt", "mine\n")
	b.git("rm", "-q", "gone.txt")
	put(t, b.repo, "b.txt", "staged\n")
	b.git("add", "b.txt")
	put(t, b.repo, "b.txt", "loose\n")
	put(t, b.repo, "c.txt", "new\n")
	return b, r
}

const others = "MM b.txt\n?? c.txt"

// Changes of the user in the way are named, and nothing is done to them before a click.
func (b *bench) refused(run string) {
	b.t.Helper()
	before := b.git("status", "--porcelain")
	if _, err := b.Accept(context.Background(), run); err == nil || !strings.Contains(err.Error(), "a.txt") {
		b.t.Fatal(err)
	}
	way := b.run(run).InTheWay
	if !slices.Equal(way, []string{"a.txt", "gone.txt", "new.txt"}) || b.git("status", "--porcelain") != before {
		b.t.Fatalf("%q\n%s", way, b.git("status", "--porcelain"))
	}
}

// One click puts them aside and merges. They can be taken in again like the work of a worker.
func TestOwnChangesPutAside(t *testing.T) {
	b, r := blocked(t)
	ctx := context.Background()
	if _, _, err := b.AcceptPast(ctx, r.ID, OwnAside, nil); err == nil || read(b.repo, "a.txt") != "mine\n" {
		t.Fatalf("done before the user saw which files: %v", err)
	}
	b.refused(r.ID)
	d, said, err := b.AcceptPast(ctx, r.ID, OwnAside, b.run(r.ID).InTheWay)
	if err != nil || d.Into != "trunk" || read(b.repo, "a.txt") != "one\ntwo\n" || read(b.repo, "new.txt") != "worker\n" || read(b.repo, "gone.txt") != "two\n" {
		t.Fatalf("%+v %v", d, err)
	}
	if got := b.git("status", "--porcelain"); got != others || read(b.repo, "b.txt") != "loose\n" {
		t.Errorf("%s", got)
	}
	if now := b.run(r.ID); now.State != RunAccepted || len(now.InTheWay) != 0 {
		t.Errorf("%+v", now)
	}
	all, err := b.Branches(ctx)
	if err != nil || len(all) != 1 || !strings.Contains(said, all[0].Name) || all[0].Title != "Changes put aside: a.txt, gone.txt, new.txt" {
		t.Fatalf("%+v %v %s", all, err, said)
	}
	if b.git("show", all[0].Name+":a.txt") != "mine" || b.git("show", all[0].Name+":new.txt") != "mine" || b.git("ls-tree", "--name-only", all[0].Name, "gone.txt") != "" {
		t.Error("the changes are not whole")
	}
	back, err := b.Bring(ctx, all[0].Name)
	if err != nil || back.Files != 3 {
		t.Errorf("%+v %v", back, err)
	}
	if _, err := b.Accept(ctx, back.ID); err == nil || len(b.run(back.ID).Conflict) != 3 { // a worker can solve it
		t.Errorf("%+v %v", b.run(back.ID), err)
	}
}

// When the merge fails after all, the files are as before and no branch is left.
func TestOwnChangesComeBack(t *testing.T) {
	b, _ := blocked(t)
	before, refs := b.git("status", "--porcelain"), b.git("for-each-ref")
	way := &deliver.InTheWay{Folder: b.repo, Into: "trunk", Tip: b.git("rev-parse", "HEAD"), Files: []string{"a.txt", "gone.txt", "new.txt"}}
	_, _, err := goPast(context.Background(), way, OwnAside, func() (string, error) {
		if read(b.repo, "a.txt") != "one\n" || read(b.repo, "new.txt") != "" || read(b.repo, "gone.txt") != "one\n" {
			t.Error("the files are still in the way")
		}
		return "", errors.New("Refused.")
	})
	if err == nil || err.Error() != "Refused." || read(b.repo, "a.txt") != "mine\n" || read(b.repo, "new.txt") != "mine\n" || read(b.repo, "gone.txt") != "" || b.git("for-each-ref") != refs {
		t.Error(err)
	}
	if now := b.git("status", "--porcelain"); now != before {
		t.Errorf("%s\n\n%s", before, now)
	}
}

// One click commits them, and nothing else of the user. Where the two then do not fit, that
// is a conflict, which a worker can solve.
func TestOwnChangesCommitted(t *testing.T) {
	b, r := blocked(t)
	b.refused(r.ID)
	_, _, err := b.AcceptPast(context.Background(), r.ID, OwnCommit, b.run(r.ID).InTheWay)
	if err == nil || !strings.Contains(err.Error(), "are in a commit on your branch trunk now. Nothing was merged") {
		t.Fatal(err)
	}
	if got := b.git("status", "--porcelain"); got != others || read(b.repo, "a.txt") != "mine\n" || b.git("show", "HEAD:a.txt") != "mine" {
		t.Errorf("%s", got)
	}
	if now := b.run(r.ID); len(now.Conflict) == 0 || len(now.InTheWay) != 0 {
		t.Errorf("%+v", now)
	}

	// Without a conflict the work is merged at once.
	b.play.write = func(folder string) { put(t, folder, "d.txt", "1\n2\n3\n4\n5\n6\nworker\n") }
	put(t, b.repo, "d.txt", "1\n2\n3\n4\n5\n6\n7\n")
	b.git("add", "d.txt")
	b.git("commit", "-q", "-m", "d", "--", "d.txt")
	next := b.build("More")
	put(t, b.repo, "d.txt", "user\n2\n3\n4\n5\n6\n7\n")
	b.Accept(context.Background(), next.ID)
	d, said, err := b.AcceptPast(context.Background(), next.ID, OwnCommit, b.run(next.ID).InTheWay)
	if err != nil || d.Into != "trunk" || said == "" || read(b.repo, "d.txt") != "user\n2\n3\n4\n5\n6\nworker\n" || b.git("status", "--porcelain") != others {
		t.Errorf("%+v %q %v", d, said, err)
	}
}

// What git ignores can hold a secret, and of what is staged in another version one would be
// lost: neither is offered.
func TestOwnChangesNotOffered(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.play.write = func(folder string) {
		put(t, folder, "a.txt", "worker\n")
		put(t, folder, "key.txt", "worker\n")
	}
	r := b.build("Work")
	put(t, b.repo, "key.txt", "secret\n")
	os.WriteFile(filepath.Join(b.repo, ".git", "info", "exclude"), []byte("key.txt\n"), 0o600)
	for range 2 {
		if _, err := b.Accept(ctx, r.ID); err == nil || len(b.run(r.ID).InTheWay) != 0 {
			t.Errorf("%v %q", err, b.run(r.ID).InTheWay)
		}
		if _, _, err := b.AcceptPast(ctx, r.ID, OwnCommit, b.run(r.ID).InTheWay); err == nil || b.git("rev-list", "--count", "HEAD") != "1" {
			t.Error(err)
		}
		os.Remove(filepath.Join(b.repo, "key.txt"))
		put(t, b.repo, "a.txt", "staged\n")
		b.git("add", "a.txt")
		put(t, b.repo, "a.txt", "loose\n")
	}
}

// A merge that the user's own open changes hold up is nothing for a worker, and is not
// taken for the conflict of an earlier try.
func TestOwnChangesAreNothingToRepair(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.play.write = func(folder string) { put(t, folder, "a.txt", "worker\n") }
	run := b.build("Change a")
	_ = b.change(run.ID, func(k *kept) { k.Conflict = []string{"a.txt"} })
	put(t, b.repo, "a.txt", "mine\n")
	if _, err := b.Accept(ctx, run.ID); err == nil || !strings.Contains(err.Error(), "No worker can repair that") || len(b.run(run.ID).Conflict) != 0 {
		t.Errorf("%v %+v", err, b.run(run.ID))
	}
	b.git("checkout", "-q", "a.txt")
	if _, err := b.Accept(ctx, run.ID); err != nil {
		t.Error(err)
	}
}

func TestClickKeepsItsOriginalFiles(t *testing.T) {
	for _, action := range []OwnWay{OwnAside, OwnCommit} {
		b, r := blocked(t)
		b.git("reset", "--quiet", "HEAD", "--", "gone.txt")
		b.git("checkout", "--", "gone.txt")
		if err := os.Remove(filepath.Join(b.repo, "new.txt")); err != nil {
			t.Fatal(err)
		}
		clicked := b.run(r.ID).InTheWay
		if !slices.Equal(clicked, []string{"a.txt"}) {
			t.Fatal(clicked)
		}
		put(t, b.repo, "new.txt", "saved\n")
		if now := b.run(r.ID); len(now.InTheWay) != 2 {
			t.Fatal(now)
		}
		refs := b.git("for-each-ref")
		if _, _, err := b.AcceptPast(t.Context(), r.ID, action, clicked); err == nil || b.git("for-each-ref") != refs || read(b.repo, "new.txt") != "saved\n" || read(b.repo, "a.txt") != "mine\n" {
			t.Fatal(err)
		}
	}
}

func TestFailedRetryKeepsLaterSave(t *testing.T) {
	b, _ := blocked(t)
	way := &deliver.InTheWay{Folder: b.repo, Into: "trunk", Tip: b.git("rev-parse", "HEAD"), Files: []string{"a.txt", "gone.txt", "new.txt"}}
	_, _, err := goPast(t.Context(), way, OwnAside, func() (string, error) {
		put(t, b.repo, "a.txt", "later\n")
		return "", errors.New("Refused.")
	})
	if err == nil || !strings.Contains(err.Error(), "put-aside-") || read(b.repo, "a.txt") != "later\n" || !strings.Contains(b.git("branch"), "put-aside-") {
		t.Fatal(err)
	}
}

func TestAsideOnlyStagedDeletion(t *testing.T) {
	b := newBench(t)
	b.git("rm", "a.txt")
	way := &deliver.InTheWay{Folder: b.repo, Into: "trunk", Tip: b.git("rev-parse", "HEAD"), Files: []string{"a.txt"}}
	_, _, err := goPast(t.Context(), way, OwnAside, func() (string, error) {
		if read(b.repo, "a.txt") != "one\n" || b.git("status", "--porcelain") != "" {
			t.Fatal("the original file was not restored")
		}
		return "trunk", nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAsideFailedStagingDropsBranch(t *testing.T) {
	b := newBench(t)
	put(t, b.repo, "a.txt", "mine\n")
	files := ownFiles(&deliver.InTheWay{Folder: b.repo, Into: "trunk", Tip: b.git("rev-parse", "HEAD"), Files: []string{"a.txt"}})
	k, err := files.Keep(t.Context(), "Local edits")
	if err != nil {
		t.Fatal(err)
	}
	refs := b.git("for-each-ref")
	put(t, b.repo, ".git/index.lock", "")
	err = files.Aside(t.Context(), k, "saved")
	if err == nil || !strings.Contains(err.Error(), "Nothing was changed") || b.git("for-each-ref") != refs || read(b.repo, "a.txt") != "mine\n" || b.git("diff", "--cached") != "" {
		t.Fatal(err)
	}
}
