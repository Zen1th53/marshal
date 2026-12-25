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
	"github.com/Zen1th53/marshal/internal/work/git"
)

// What is said before an Accept is what the Accept is then refused for.
func TestOwnChangesSaidAsRefused(t *testing.T) {
	for name, change := range map[string]func(b *bench){
		"nothing":        func(b *bench) {},
		"changed":        func(b *bench) { put(t, b.repo, "a.txt", "mine\n") },
		"staged":         func(b *bench) { put(t, b.repo, "a.txt", "mine\n"); b.git("add", "a.txt") },
		"new":            func(b *bench) { put(t, b.repo, "new [1].txt", "mine\n") },
		"gone":           func(b *bench) { os.Remove(filepath.Join(b.repo, "a.txt")) },
		"gone, staged":   func(b *bench) { b.git("rm", "-q", "a.txt") },
		"renamed":        func(b *bench) { b.git("mv", "a.txt", "z.txt") },
		"another file":   func(b *bench) { put(t, b.repo, "b.txt", "mine\n") },
		"another branch": func(b *bench) { b.git("checkout", "-q", "-b", "side"); put(t, b.repo, "a.txt", "mine\n") },
		"conflict": func(b *bench) {
			put(t, b.repo, "a.txt", "other\n")
			b.git("commit", "-q", "-a", "-m", "other")
			put(t, b.repo, "a.txt", "mine\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, ctx := newBench(t), context.Background()
			put(t, b.repo, "b.txt", "one\n")
			b.git("add", "-A")
			b.git("commit", "-q", "-m", "second")
			b.play.write = func(folder string) {
				put(t, folder, "a.txt", "one\ntwo\n")
				put(t, folder, "new [1].txt", "worker\n")
			}
			r := b.build("Work")
			change(b)
			said := b.run(r.ID).InTheWay
			k, _ := b.load(r.ID)
			var way *deliver.InTheWay
			_, err := deliver.Merge(ctx, git.Run, k.Top, k.Branch, k.Into, "Work")
			if errors.As(err, &way); way == nil && len(said) > 0 || way != nil && !slices.Equal(said, way.Files) {
				t.Errorf("said %q, refused: %v", said, err)
			}
		})
	}
}

// The files in the way are there before any Accept, also after a restart. The first click
// on either way does it, and when the user settles it, nothing is said any more.
func TestOwnChangesSaidBefore(t *testing.T) {
	for _, own := range []OwnWay{OwnAside, OwnCommit} {
		b, ctx := newBench(t), context.Background()
		b.play.write = func(folder string) { put(t, folder, "d.txt", "1\n2\n3\n4\n5\n6\nworker\n") }
		put(t, b.repo, "d.txt", "1\n2\n3\n4\n5\n6\n7\n")
		b.git("add", "d.txt")
		b.git("commit", "-q", "-m", "d")
		r := b.build("Work")
		mine := "user\n2\n3\n4\n5\n6\n7\n"
		put(t, b.repo, "d.txt", mine)
		b.Head = b.next()
		if now := b.run(r.ID); !slices.Equal(now.InTheWay, []string{"d.txt"}) || now.Wants != WantsWord || now.Why != "" {
			t.Fatalf("%+v", now)
		}
		b.git("checkout", "-q", "--", "d.txt")
		if now := b.run(r.ID); len(now.InTheWay) != 0 {
			t.Errorf("%+v", now)
		}
		put(t, b.repo, "d.txt", mine)
		b.run(r.ID)
		if d, said, err := b.AcceptPast(ctx, r.ID, own); err != nil || d.Into != "trunk" || said == "" {
			t.Errorf("%s: %+v %q %v", own, d, said, err)
		}
		if now := b.run(r.ID); now.State != RunAccepted || len(now.InTheWay) != 0 {
			t.Errorf("%+v", now)
		}
	}
}

// Where no click can help it is said all the same, in words.
func TestOwnChangesSaidInWords(t *testing.T) {
	b := newBench(t)
	b.play.write = func(folder string) { put(t, folder, "a.txt", "worker\n") }
	r := b.build("Work")
	put(t, b.repo, "a.txt", "staged\n")
	b.git("add", "a.txt")
	put(t, b.repo, "a.txt", "loose\n")
	if now := b.run(r.ID); len(now.InTheWay) != 0 || !strings.Contains(now.Why, "also changes a.txt, and there you have changes of your own") {
		t.Errorf("%+v", now)
	}
	b.git("reset", "-q", "--hard")
	if now := b.run(r.ID); now.Why != "" {
		t.Errorf("%q", now.Why)
	}
}

// As long as the older Marshal is open, its work is named with the reason why it is not
// offered, each work once.
func TestHeldBranchesAreExplained(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.autoRun()
	b.older("marshal/RUN-18/hours", "trunk", "hours.txt")
	if said, err := b.BranchesHeld(ctx); said != "" || err != nil {
		t.Errorf("%q %v", said, err)
	}
	b.OlderOpen(true)
	said, err := b.BranchesHeld(ctx)
	if err != nil || strings.Count(said, "“") != 2 || !strings.Contains(said, "hours.txt”") || !strings.Contains(said, "still has this folder open") {
		t.Errorf("%q %v", said, err)
	}
	if all, _ := b.Branches(ctx); len(all) != 0 {
		t.Errorf("%+v", all)
	}
	b.OlderOpen(false)
	if said, _ := b.BranchesHeld(ctx); said != "" {
		t.Errorf("%q", said)
	}
}

// A merge of a run that is not kept here is named without the worker's branch.
func TestMergeWithoutItsRun(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	r := b.build("Write the page")
	if _, err := b.Accept(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	b.needs.Store = memory()
	all, err := b.next().Sources(ctx)
	if err != nil || !slices.ContainsFunc(all, func(s Source) bool { return s.Title == "Taken in: Write the page" }) {
		t.Errorf("%+v %v", all, err)
	}
}
