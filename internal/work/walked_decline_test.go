//go:build unix

package work

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const cardWithCoupon, cardWithout = `{"address":"price","children":["cart","coupon"]}`, `{"address":"price","children":["cart"]}`

// grownFor is finished work in the branch price/coupon, which was grown for it. dirty is what git
// status says of its files, and commits what it answers to a commit.
func grownFor(t *testing.T, dirty string, commits int) (h *Head, asked *int, committed *[]string) {
	t.Helper()
	asked, committed = new(int), &[]string{}
	n := shop(t)
	write(t, n.Folder, "price/node.json", cardWithCoupon)
	write(t, n.Folder, "price/coupon/node.json", `{"address":"price/coupon","children":[]}`)
	write(t, n.Folder, "price/coupon/doc.go", "package coupon\n")
	gone := []string{"price/coupon/doc.go", "price/coupon/node.json"}
	n.DropBranch = func(_ context.Context, at TreeHead) ([]string, []string, error) {
		*asked++
		if at.Head != "price/coupon" {
			t.Errorf("asked for %+v", at)
		}
		if err := os.RemoveAll(filepath.Join(n.Folder, "price", "coupon")); err != nil {
			t.Error(err)
		}
		write(t, n.Folder, "price/node.json", cardWithout)
		return gone, []string{"price/node.json"}, nil
	}
	h = connected(n)
	t.Cleanup(h.Close)
	plain := newHistory(n.Folder, map[string]string{}, nil).git(t)
	h.workers.Git = func(ctx context.Context, dir string, a ...string) (string, string, int) {
		if a[0] == "--literal-pathspecs" {
			a = a[1:]
		}
		switch a[0] {
		case "status":
			return dirty, "", 0
		case "add":
			return "", "", 0
		case "commit":
			*committed = append(*committed, a[slices.Index(a, "--")+1:]...)
			return "", "", commits
		case "restore":
			write(t, n.Folder, "price/node.json", cardWithCoupon)
			write(t, n.Folder, "price/coupon/node.json", `{"address":"price/coupon","children":[]}`)
			write(t, n.Folder, "price/coupon/doc.go", "package coupon\n")
			return "", "", 0
		}
		return plain(ctx, dir, a...)
	}
	k := kept{Run: Run{ID: "run", Task: Task{Title: "price/coupon"}, Branch: "topic", Commit: "worker", Base: "base", Into: "main", State: RunFinished},
		Top: n.Folder, Owner: "run", Scope: TreeHead{Head: "price/coupon", Folder: "price/coupon", Revision: 1, Digest: "digest", Reference: "place"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	return h, asked, committed
}

func declined(t *testing.T, h *Head) Run {
	t.Helper()
	runs, err := h.SavedRuns()
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(runs, func(r Run) bool { return r.ID == "run" })
	if _, _, err := h.Decide(t.Context(), "run", runs[at].Decision, false, "", nil); err != nil {
		t.Fatal(err)
	}
	runs, _ = h.SavedRuns()
	at = slices.IndexFunc(runs, func(r Run) bool { return r.ID == "run" })
	if runs[at].State != RunDeclined {
		t.Fatalf("%+v", runs[at])
	}
	return runs[at]
}

// The branch price/coupon was grown for an order whose work was declined. Its folder stayed in main
// with two files, the card above went on naming it, and nobody said so.
func TestDeclineTakesTheFolderOfANewBranchAway(t *testing.T) {
	h, _, committed := grownFor(t, "", 0)
	run := declined(t, h)
	if _, err := os.Stat(filepath.Join(h.needs.Folder, "price", "coupon")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the folder is still there")
	}
	if want := []string{"price/coupon/doc.go", "price/coupon/node.json", "price/node.json"}; !slices.Equal(*committed, want) {
		t.Errorf("committed %q", *committed)
	}
	if !strings.Contains(run.Why, "price/coupon") || !strings.Contains(run.Why, "nothing else was put into it") || run.Folder == "" {
		t.Errorf("the card says %q", run.Why)
	}
}

func TestDeclineLeavesAFolderThatIsInUse(t *testing.T) {
	undecided := func(id, folder string) func(*testing.T, *Head) {
		return func(t *testing.T, h *Head) {
			if err := h.save(kept{Run: Run{ID: id, Task: Task{Title: "Other"}, Branch: "other", Commit: "other", Into: "main", State: RunFinished}, Top: h.needs.Folder, Owner: id, Scope: TreeHead{Head: folder, Folder: folder}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		dirty string
		more  func(*testing.T, *Head)
		says  string
	}{
		"something in no commit": {dirty: "?? price/coupon/idea.txt\n", says: "in no commit"},
		"other work in it":       {more: undecided("other", "price/coupon")},
		"other work above it":    {more: undecided("other", "price")},
		"a task that waits for it": {more: func(t *testing.T, h *Head) {
			if _, err := h.AddTask(Task{Head: "price/coupon", Do: "Test the coupon."}); err != nil {
				t.Fatal(err)
			}
		}},
		"another branch is open": {more: func(t *testing.T, h *Head) {
			if err := h.change("run", func(k *kept) { k.Into = "other" }); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			h, asked, committed := grownFor(t, c.dirty, 0)
			if c.more != nil {
				c.more(t, h)
			}
			if run := declined(t, h); *asked != 0 || len(*committed) != 0 || !strings.Contains(run.Folder, c.says) || c.says == "" && run.Folder != "" {
				t.Errorf("asked %d times, committed %q, says %q", *asked, *committed, run.Folder)
			}
		})
	}
	t.Run("the commit fails", func(t *testing.T) {
		h, _, _ := grownFor(t, "", 1)
		run := declined(t, h)
		if _, err := os.Stat(filepath.Join(h.needs.Folder, "price", "coupon", "doc.go")); err != nil || !strings.Contains(run.Folder, "is still in your branch") {
			t.Errorf("%v, says %q", err, run.Folder)
		}
	})
	t.Run("only the map fails", func(t *testing.T) {
		h, _, committed := grownFor(t, "", 0)
		drop := h.needs.DropBranch
		h.needs.DropBranch = func(ctx context.Context, at TreeHead) ([]string, []string, error) {
			gone, changed, _ := drop(ctx, at)
			return gone, changed, errors.New("The map could not be drawn.")
		}
		if run := declined(t, h); len(*committed) == 0 || strings.Contains(run.Folder, "still in your branch") || !strings.Contains(run.Folder, "The map could not be drawn.") {
			t.Errorf("committed %q, says %q", *committed, run.Folder)
		}
	})
}

// price/gift was connected while price/coupon was there, so the first card of price named both. Then the
// work in price/coupon was declined and its folder went, and Accept would have brought the name into main.
func TestAConnectionMadeBeforeADeclineDoesNotNameTheDeadBranch(t *testing.T) {
	const both, one = `{"address":"price","does":"Works out what a customer pays.","children":["coupon","gift"]}`, `{"address":"price","does":"Works out what a customer pays.","children":["gift"]}`
	c := giftFee
	c.project = maps.Clone(c.project)
	delete(c.project, "price/node.json")
	without := maps.Clone(c.project)
	c.project["price/coupon/node.json"], c.project["price/coupon/doc.go"] = `{"address":"price/coupon","does":"A coupon.","children":[]}`, "package coupon\n"
	naming := with(giftFee.turns[0], map[string]string{"price/node.json": both})
	c = c.after(naming, naming, with(giftFee.turns[0], map[string]string{"price/node.json": one}))
	h, r, _, last := c.connect(t)
	if last.Kind != Finished {
		t.Fatal(last)
	}
	if made, _ := h.load("run"); r.files[made.Joined]["price/node.json"] != both {
		t.Fatal("the first connection does not name both")
	}
	r.files["dropped"], r.refs["main"] = without, "dropped"
	_, _, err := h.Decide(t.Context(), "run", card(t, h).Decision, true, "", nil)
	if !errors.Is(err, ErrConnectingAgain) || r.refs["main"] != "dropped" {
		t.Fatalf("the name of a branch that is gone is taken in: %v\n%s", err, r.files[r.refs["main"]]["price/node.json"])
	}
	h.wait.Wait()
	if _, _, err := h.Decide(t.Context(), "run", card(t, h).Decision, true, "", nil); err != nil {
		t.Fatal(err)
	}
	if got := r.files[r.refs["main"]]["price/node.json"]; got != one {
		t.Errorf("in main now: %s", got)
	}
}
