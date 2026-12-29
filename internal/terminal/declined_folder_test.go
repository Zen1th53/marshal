package terminal

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

// A decline says what became of the folder of a new branch, on the page of the work and on its card.
func TestDeclineSaysWhatBecameOfTheFolder(t *testing.T) {
	const note = "The folder price/coupon, which was new for this work, is gone from your branch main too, because nothing else was put into it."
	run := Run{ID: "coupon", Decision: "shown", State: RunFailed, Task: Task{Title: "Coupon"}, Why: uncommittedPlace}
	broken := run
	broken.Why, broken.State, broken.Branch, broken.TreeCheck = "", RunFinished, "work", &TreeCheck{Refused: true, First: "coupon.go, line 2 points sideways."}
	for name, c := range map[string]struct {
		run    Run
		clicks []string
	}{
		"on its page": {run, []string{"Show the work", "[ Decline ]"}},
		"on its card": {broken, []string{"[ Decline ]"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, n := joined()
			var declined atomic.Bool
			n.Work.Runs = func() ([]Run, error) {
				r := c.run
				if declined.Load() {
					r.State, r.TreeCheck, r.Why = RunDeclined, nil, note
				}
				return []Run{r}, nil
			}
			n.Work.Build = func(context.Context, Task, Choice) <-chan Event { return nil }
			n.Work.Decline = func(context.Context, string, string) (Delivery, error) {
				declined.Store(true)
				return Delivery{Note: note}, nil
			}
			s := sit(t, n)
			for _, label := range c.clicks {
				s.treeClick(label)
			}
			s.sees("─ The folder price/coupon, which was new for this work, is gone from your branch main too")
			if name == "on its page" {
				s.sees("nothing else was put into it.") // the whole sentence is the reason of the work
			}
		})
	}
}

// Work that was declined is not offered for an Accept, as on the page.
func TestDeclinedWorkIsNotAccepted(t *testing.T) {
	_, needs, _, _ := two()
	needs.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "s", Task: Task{Title: "Paint the fence"}, State: RunDeclined, Branch: "b", Into: "main"}}, nil
	}
	needs.Work.Diff = func(context.Context, string) (Diff, error) { return Diff{}, nil }
	needs.Work.Accept = func(context.Context, string, string, string) (Delivery, error) { return Delivery{}, nil }
	needs.Work.Decline = func(context.Context, string, string) (Delivery, error) { return Delivery{}, nil }
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  All workers", "  Paint the fence")
	s.sees("[ Show the changes ]")
	if text := s.glass.text(); strings.Contains(text, "Accept into") {
		t.Error(text)
	}
}

// Nothing on the page of declined work speaks of a merge, or offers one.
func TestDeclinedWorkSpeaksOfNoMerge(t *testing.T) {
	for name, run := range map[string]Run{
		"lines would go":      {Dropped: []Dropped{{Path: "greet.go", Lines: []string{"return 1"}}}},
		"gone on from":        {GoneOn: true},
		"changes are waiting": {InTheWay: []string{"beds.txt"}},
		"mended after a no":   {},
	} {
		t.Run(name, func(t *testing.T) {
			run.ID, run.Task, run.State, run.Branch, run.Into = "s", Task{Title: "Paint the fence"}, RunDeclined, "b", "main"
			_, needs, _, _ := two()
			needs.Work.Runs = func() ([]Run, error) { return []Run{run}, nil }
			needs.Work.Diff = func(context.Context, string) (Diff, error) { return Diff{}, nil }
			needs.Work.Accept = func(context.Context, string, string, string) (Delivery, error) { return Delivery{}, nil }
			needs.Work.AcceptPast = func(context.Context, string, string, string, []string, bool) (Delivery, string, error) {
				return Delivery{}, "", nil
			}
			s := sit(t, needs)
			if name == "mended after a no" { // a worker here had brought both changes together
				s.post(func(w *window) { w.jobs = append(w.jobs, &talk{job: &job{id: "s", mends: true, told: true}}) })
			}
			s.menu("Functions")
			s.tap("  All workers")
			if run.GoneOn {
				s.tap("[ Show 1 earlier version ]")
			}
			s.tap("  Paint the fence")
			s.sees("[ Show the changes ]")
			text := s.glass.text()
			for _, no := range []string{"If you merge this", "before you merge it", "[ Accept", "[ Merge this", "then merge ]"} {
				if strings.Contains(text, no) {
					t.Errorf("%q in:\n%s", no, text)
				}
			}
		})
	}
}
