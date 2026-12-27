package work

import (
	"testing"
	"time"
)

func TestOnlyLatestDecision(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: memory()})
	first := Run{ID: "first", State: RunFinished, Branch: "marshal/first", Base: "base", Commit: "one", Files: 1}
	if err := h.save(kept{Run: first}); err != nil {
		t.Fatal(err)
	}
	second := Run{ID: "second", From: first.ID, State: RunStopped, Started: first.Started.Add(time.Minute),
		Branch: "marshal/second", Base: first.Base, Commit: "two", Files: 1,
		Breaks: TreeFindings{{File: "basket/index.js", Line: 1, Rule: "Basket points sideways to goods."}}}

	check := func(next Run, wantLater bool) {
		t.Helper()
		if err := h.save(kept{Run: next}); err != nil {
			t.Fatal(err)
		}
		runs, err := h.SavedRuns()
		if err != nil || len(runs) != 2 {
			t.Fatalf("got %d runs, error %v", len(runs), err)
		}
		later, earlier := runs[0], runs[1]
		if wantLater {
			if later.Wants != WantsWord || later.Repair == nil || earlier.Wants != "" || earlier.Newer != next.ID {
				t.Errorf("later wants %q, earlier wants %q with newer %q", later.Wants, earlier.Wants, earlier.Newer)
			}
		} else if later.Wants != "" || earlier.Wants != WantsWord || earlier.Newer != "" {
			t.Errorf("expected only the earlier decision, got later %q, earlier %q with newer %q", later.Wants, earlier.Wants, earlier.Newer)
		}
	}
	check(second, true)
	failed := second
	failed.State = RunFailed
	check(failed, true)
	declined := second
	declined.State = RunDeclined
	check(declined, false)
	empty := second
	empty.Empty = true
	check(empty, false)
	legacy := second
	legacy.Files = 0
	check(legacy, false)
	second.Breaks = nil
	check(second, false)
}
