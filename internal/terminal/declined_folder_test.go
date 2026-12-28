package terminal

import (
	"context"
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
		"on its page": {run, []string{"Show the work", "Put it aside"}},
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
