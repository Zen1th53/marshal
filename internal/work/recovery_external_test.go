//go:build external

package work

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
)

func TestReviewedSourceMovesBeforeClick(t *testing.T) {
	b := newBench(t)
	r := b.build("Greeting")
	if last := b.read(b.Review(t.Context(), ReviewOrder{Run: r.ID, Engine: EngineChoice{Engine: "played"}})); last.Kind != Finished || last.Review == nil {
		t.Fatal(last)
	}
	k, err := b.load(r.ID)
	if err != nil || k.ReviewTip != r.Commit {
		t.Fatal(k, err)
	}
	before := b.git("rev-parse", "HEAD")
	commits(t, k.Path, "late.txt", "Later change")
	if _, err := b.next().Accept(t.Context(), r.ID); !errors.Is(err, deliver.SourceChanged) || b.git("rev-parse", "HEAD") != before {
		t.Fatal(err)
	}
}

func TestGitRestartBetweenDeliveryWrites(t *testing.T) {
	for _, cut := range []string{"record", "read-tree", "update-ref"} {
		t.Run(cut, func(t *testing.T) {
			b := newBench(t)
			r := b.build("Greeting")
			k, err := b.load(r.ID)
			if err != nil {
				t.Fatal(err)
			}
			put(t, b.repo, "mine.txt", "Ўзбекча 😀\n")
			b.git("add", "mine.txt")
			put(t, b.repo, "mine.txt", "Русский\n")
			interrupted := errors.New("Interrupted.")
			func() {
				defer func() {
					if v := recover(); v != interrupted {
						t.Fatal(v)
					}
				}()
				run := func(ctx context.Context, dir string, args ...string) (string, string, int) {
					out, says, code := git.Run(ctx, dir, args...)
					if args[0] == cut && code == 0 {
						panic(interrupted)
					}
					return out, says, code
				}
				_, err := deliver.Merge(t.Context(), run, putFiles, b.repo, r.Branch, r.Into, "Greeting", r.Commit, func(_, made string) (string, error) { return made, nil }, func(c deliver.Checkout) error {
					k.PendingInto, k.PendingSource, k.Checkout = r.Into, r.Commit, c
					if err := b.save(k); err != nil {
						return err
					}
					if cut == "record" {
						panic(interrupted)
					}
					return nil
				})
				t.Fatal("did not reach cut", cut, err)
			}()
			for range 2 {
				h := b.next()
				got, err := h.ended(r.ID)
				if err != nil || (got.State == RunAccepted) != (cut != "record") {
					t.Fatal(got, err)
				}
			}
			if b.git("show", ":mine.txt") != "Ўзбекча 😀" || read(b.repo, "mine.txt") != "Русский\n" {
				t.Fatal("user changes lost")
			}
			if cut != "record" && (b.git("rev-parse", "HEAD^2") != r.Commit || read(b.repo, "hello.txt") != "hello\n") {
				t.Fatal("incomplete merge")
			}
		})
	}
}

func TestTwoGitWindowsAndUnstagedDeletion(t *testing.T) {
	b := newBench(t)
	b.needs.Tree = nil
	b.play.write = func(folder string) { put(t, folder, "a.txt", "worker\n") }
	r := b.build("Change one")
	if err := os.Remove(filepath.Join(b.repo, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Accept(t.Context(), r.ID); err == nil {
		t.Fatal("overwrote deletion")
	}
	if _, err := os.Stat(filepath.Join(b.repo, "a.txt")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	b.git("checkout", "--", "a.txt")
	other := b.next()
	results := make(chan error, 2)
	for _, h := range []*Head{b.Head, other} {
		go func() { _, err := h.Accept(t.Context(), r.ID); results <- err }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := other.Decline(t.Context(), r.ID); err == nil || b.git("rev-list", "--count", "--first-parent", "HEAD") != "2" {
		t.Fatal(err)
	}
}

func TestLargeGitDelivery(t *testing.T) {
	if testing.Short() {
		t.Skip("large repository")
	}
	b := newBench(t)
	b.play.write = func(folder string) {
		for i := range 5000 {
			put(t, folder, fmt.Sprintf("иш-%d.txt", i), "Salom 😀\n")
		}
	}
	start := time.Now()
	r := b.build("Many files")
	if r.Files != 5000 {
		t.Fatal(r.Files)
	}
	t.Log("build", time.Since(start))
	start = time.Now()
	if _, err := b.next().Accept(t.Context(), r.ID); err != nil || b.git("status", "--porcelain") != "" {
		t.Fatal(err)
	}
	t.Log("merge and status", time.Since(start))
}
