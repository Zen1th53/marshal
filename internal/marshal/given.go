package marshal

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// What was clicked on the page on a question of a worker, for the terminal window. The work branch
// tells that a question is open or taken back, and not what it was answered with. What was clicked
// in the terminal, that window knows itself.

// given are the answers that were clicked on the page.
type given struct {
	mu    sync.Mutex
	all   map[string][]click // by job, in their order
	ears  map[*ear]bool
	grown chan struct{} // closed when anything here changes
}

type click struct{ question, choice string } // without a choice the one before did not arrive

// ear is the terminal window as it follows one job.
type ear struct {
	job   string
	told  int             // how many clicks of the job it has
	known map[string]bool // the questions that it has
}

// change does one under the lock and wakes who waits.
func (g *given) change(one func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	one()
	if g.grown != nil {
		close(g.grown)
		g.grown = nil
	}
}

// wake is closed at the next change. The lock is held.
func (g *given) wake() <-chan struct{} {
	if g.grown == nil {
		g.grown = make(chan struct{})
	}
	return g.grown
}

func (g *given) add(job, question, choice string) {
	g.change(func() {
		if g.all == nil {
			g.all = map[string][]click{}
		}
		g.all[job] = append(g.all[job], click{question, choice})
	})
}

// heard waits until the window has all clicks of a job, if it shows that question. A window that
// does not listen does not hold up the worker.
func (g *given) heard(job, question string) {
	enough := time.After(time.Second)
	for {
		g.mu.Lock()
		behind := false
		for e := range g.ears {
			behind = behind || e.job == job && e.known[question] && e.told < len(g.all[job])
		}
		wake := g.wake()
		g.mu.Unlock()
		if !behind {
			return
		}
		select {
		case <-wake:
		case <-enough:
			return
		}
	}
}

// next is the first click that the window does not have, of a question that it has.
func (g *given) next(e *ear) (c click, is bool, wake <-chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if all := g.all[e.job]; e.told < len(all) && e.known[all[e.told].question] {
		return all[e.told], true, nil
	}
	return click{}, false, g.wake()
}

// asks reports whether a question of a job is the one that waits for the user.
func (r *root) asks(job, question string) bool {
	return slices.ContainsFunc(r.work.Jobs(), func(j work.Job) bool { return j.ID == job && j.Question != nil && j.Question.ID == question })
}

// clickedOnPage carries out a click on the page. The window has it before the worker, and so
// before all that the worker does because of it, and before the question is gone.
func (r *root) clickedOnPage(job, question, choice string, answer func() error) error {
	if !r.asks(job, question) {
		return answer()
	}
	r.given.add(job, question, choice)
	r.given.heard(job, question)
	err := answer()
	if err != nil {
		r.given.add(job, question, "")
	}
	return err
}

// withClicks gives the terminal window the events of a job, and between them what is clicked on
// the page on the questions that the window has.
func (r *root) withClicks(ctx context.Context, in <-chan work.Event) <-chan terminal.Event {
	out := make(chan terminal.Event)
	e := &ear{known: map[string]bool{}}
	r.given.change(func() {
		if r.given.ears == nil {
			r.given.ears = map[*ear]bool{}
		}
		r.given.ears[e] = true
	})
	go func() {
		defer close(out)
		defer r.given.change(func() { delete(r.given.ears, e) })
		give := func(one terminal.Event) {
			select {
			case out <- one:
			case <-ctx.Done(): // the sender ends with ctx as well
			}
		}
		for {
			c, is, wake := r.given.next(e)
			if is {
				give(terminal.Event{Kind: terminal.Answered, Job: e.job, QuestionID: c.question, Answer: c.choice})
				r.given.change(func() { e.told++ })
				continue
			}
			select {
			case one, more := <-in:
				if !more {
					return
				}
				give(r.toTerminalWorkEvent(one))
				if one.Job != "" && e.job != one.Job || one.Kind == work.Asked {
					r.given.change(func() {
						e.job = cmp.Or(one.Job, e.job)
						if one.Kind == work.Asked {
							e.known[one.Question.ID] = true
						}
					})
				}
			case <-wake:
			}
		}
	}()
	return out
}
