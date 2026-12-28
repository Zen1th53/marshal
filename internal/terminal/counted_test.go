package terminal

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// A worker added price/gift/gift.go; the engine that connected the branch then changed
// price/price.go. Both changes are merged together, so both are counted.
func TestConnectedWorkIsCounted(t *testing.T) {
	_, n := joined()
	var mu sync.Mutex
	r := Run{ID: "private-key", Decision: "shown", Task: Task{Title: "A giftfee for each wrapped piece"}, State: RunFinished,
		Branch: "work", Into: "main", Files: 1, Added: 5, CanUndoJoin: true, Why: doesNot}
	n.Work.Runs = func() ([]Run, error) { mu.Lock(); defer mu.Unlock(); return []Run{r}, nil }
	n.Work.Diff = func(context.Context, string) (Diff, error) {
		return Diff{Files: []Changed{{Path: "price/gift/gift.go", Change: "added", Added: 5},
			{Path: "price/price.go", Change: "changed", Added: 4, Removed: 2}}}, nil
	}
	n.Tree.UndoJoin = func(context.Context, string, string) error { return nil }
	s := sit(t, n)
	s.sees("A giftfee")
	s.treeClick("A result waits for you")
	s.sees("[ Back ]")
	s.reads("2 files changed, +9 −2")
}

// The count is that of the version shown. It stays after the merge and after a failed read,
// and the worker's own figures come back when the connection is taken out.
func TestCountFollowsTheVersion(t *testing.T) {
	_, n := joined()
	r := Run{ID: "private-key", State: RunFinished, Branch: "work", Files: 1, Added: 5}
	var diff Diff
	var failed error
	n.Work.Runs = func() ([]Run, error) { return []Run{r}, nil }
	n.Work.Diff = func(context.Context, string) (Diff, error) { return diff, failed }
	w := &window{needs: n, ctx: context.Background()}
	figures := func(step, want string) {
		all, _ := w.runs()
		if got := w.figures(all[0]); got != want {
			t.Fatalf("%s: %q, want %q", step, got, want)
		}
	}
	connect := func(decision string, added int) {
		r.Decision, r.CanUndoJoin = decision, true
		diff = Diff{Files: []Changed{{Added: 5}, {Added: added, Removed: 2}}}
	}
	connect("first", 4)
	failed = errors.New("Git did not answer.")
	figures("not read yet", "1 file changed, +5 −0")
	failed = nil
	figures("connected", "2 files changed, +9 −2")
	connect("second", 6)
	figures("connected again", "2 files changed, +11 −2")
	connect("third", 7)
	failed = errors.New("Git did not answer.")
	figures("failed read", "2 files changed, +11 −2")
	r.State, r.CanUndoJoin = RunAccepted, false
	figures("merged", "2 files changed, +11 −2")
	r.State = RunFinished
	figures("taken out", "1 file changed, +5 −0")
}
