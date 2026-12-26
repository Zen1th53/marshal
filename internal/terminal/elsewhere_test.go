package terminal

import (
	"context"
	"testing"
	"time"
)

// What the other window decides, saves and proposes is heard here, with the signal and
// without it, also on a page that is open.
func TestTheOtherWindowIsHeard(t *testing.T) {
	for _, signals := range []bool{true, false} {
		_, needs := joined()
		var runs kept[[]Run]
		var copies kept[[]SavedCopy]
		done := Run{ID: "a", Task: Task{Title: "Dig a pond"}, State: RunFinished, Branch: "b"}
		needs.Work.Runs = func() ([]Run, error) { return runs.get(), nil }
		needs.Copies = Copies{List: func() ([]SavedCopy, int, error) { return copies.get(), 0, nil }, Save: func() error { return nil }}
		changed := make(chan struct{})
		if signals {
			needs.Changed = func(context.Context) <-chan struct{} { return changed }
		}
		s := sit(t, needs)
		if !signals {
			s.post(func(w *window) { w.followChanges(5 * time.Millisecond) })
		}
		tell := func() {
			if signals {
				changed <- struct{}{}
			}
		}
		s.sees("Ready")
		runs.set([]Run{done})
		tell()
		s.sees("[ A result waits for you ]")
		s.post(func(w *window) { w.openCopies() })
		s.until("read the copies", func() bool { return s.within(func(w *window) bool { return w.page != nil && !w.page.waiting }) })
		copies.set([]SavedCopy{{ID: "c", Name: "orchard", Made: time.Date(2026, 1, 2, 9, 0, 0, 0, time.Local)}})
		tell()
		s.sees("orchard")
		s.post(func(w *window) { w.openRuns("All workers", nil) })
		s.sees("Dig a pond")
		done.State = RunAccepted
		runs.set([]Run{done})
		tell()
		s.loses("[ A result waits for you ]")
		s.loses("ready for you")
		if signals {
			close(changed)
		}
	}
}

func TestWhatWaitsIsCounted(t *testing.T) {
	if !(Run{State: RunFailed, Branch: "b", Limit: &UsedUp{}}).met() || (Run{State: RunFailed, Branch: "b", Limit: &UsedUp{}, Settled: true}).met() {
		t.Error("who waits")
	}
	met, done := Run{State: RunFailed, Branch: "b", Limit: &UsedUp{}}, Run{State: RunFinished, Branch: "b"}
	for want, all := range map[string][]Run{"": nil, "A worker met a limit": {met}, "2 pieces of work wait for you": {met, done}, "2 workers met a limit": {met, met},
		"2 results wait for you": {done, done}} {
		if got := (&window{results: all}).resultsButton().Label; got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
}
