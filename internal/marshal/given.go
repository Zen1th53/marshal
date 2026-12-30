package marshal

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// What was clicked in one window on a question of a worker, for the other one. The work branch
// tells that a question is open or taken back, and not what it was answered with. What was clicked
// in a window itself, that one knows.

// given are the answers that were clicked in one window.
type given struct {
	mu    sync.Mutex
	all   map[string][]click // by job, in their order
	late  map[click]bool     // the clicks that were refused, with the job in the place of the choice
	ears  map[*ear]bool
	grown chan struct{} // closed when anything here changes
}

type click struct{ question, choice string } // without a choice the one before did not arrive

// ear is the other window as it follows one job.
type ear struct {
	job   string
	told  int             // how many clicks of the job it has
	known map[string]bool // the questions that it has
	taken map[string]bool // those of them that were taken back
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

// shows reports whether the window has a question that was not taken back.
func (g *given) shows(job, question string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for e := range g.ears {
		if e.job == job && e.known[question] && !e.taken[question] {
			return true
		}
	}
	return false
}

// has reports whether a question was answered in this window, and the answer has arrived or is on
// its way.
func (g *given) has(job, question string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, c := range slices.Backward(g.all[job]) {
		if c.question == question {
			return c.choice != ""
		}
	}
	return false
}

// refused notes that a click in this window did not count.
func (g *given) refused(job, question string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.late == nil {
		g.late = map[click]bool{}
	}
	g.late[click{question, job}] = true
}

func (g *given) wasRefused(job, question string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.late[click{question, job}]
}

// answered reports whether a question has its answer, from either window.
func (r *root) answered(job, question string) bool {
	return r.onPage.has(job, question) || r.inTerminal.has(job, question)
}

// asks reports whether a question of a job waits for the user. The work branch names only the first
// one, and a worker can ask more at once: then it is one that the other window shows and that has no
// answer from either of them.
func (r *root) asks(in *given, job, question string) bool {
	return slices.ContainsFunc(r.work.Jobs(), func(j work.Job) bool {
		return j.ID == job && j.Question != nil && (j.Question.ID == question ||
			in.shows(job, question) && !r.answered(job, question))
	})
}

// answeredIn carries out a click in one window. The other one has it before the worker, and so
// before all that the worker does because of it, and before the question is gone. Of two clicks on
// one question at the same moment the second waits until the first has counted or not. So no window
// is told of a click that does not count because of the other one.
func (r *root) answeredIn(in *given, job, question, choice string, answer func() error) error {
	one, _ := r.clicking.LoadOrStore(click{question, job}, new(sync.Mutex))
	one.(*sync.Mutex).Lock()
	defer one.(*sync.Mutex).Unlock()
	asks := r.asks(in, job, question)
	if asks {
		in.add(job, question, choice)
		in.heard(job, question)
	}
	err := answer()
	if err != nil {
		in.refused(job, question)
		if asks {
			in.add(job, question, "")
		}
	}
	return err
}

// toTerminalWork gives the terminal window the events of a job, and between them what is clicked
// on the page.
func (r *root) toTerminalWork(ctx context.Context, in <-chan work.Event) <-chan terminal.Event {
	return withClicks(ctx, &r.onPage, r.leftOpen(&r.inTerminal), in, r.toTerminalWorkEvent, func(job string, c click) terminal.Event {
		return terminal.Event{Kind: terminal.Answered, Job: job, QuestionID: c.question, Answer: c.choice}
	})
}

// toWebWork gives the page the events of a job, and between them what is clicked in the terminal.
func (r *root) toWebWork(ctx context.Context, in <-chan work.Event) <-chan web.WorkEvent {
	return withClicks(ctx, &r.inTerminal, r.leftOpen(&r.onPage), in, toWebWorkEvent, func(job string, c click) web.WorkEvent {
		return web.WorkEvent{Kind: web.WorkAnswered, Job: job, Question: web.WorkQuestion{ID: c.question}, Answer: c.choice}
	})
}

// leftOpen reports whether a question of work that has ended was clicked in a window, and has no
// answer all the same: the work was stopped just before. The window can have taken the refusal for
// an answer from elsewhere.
func (r *root) leftOpen(in *given) func(job, question string) bool {
	return func(job, question string) bool { return in.wasRefused(job, question) && !r.answered(job, question) }
}

// withClicks gives a window the events of a job, and between them what is clicked in the other
// one on the questions that the window has. A question that is left open is taken back before the end.
func withClicks[E any](ctx context.Context, clicks *given, open func(job, question string) bool, in <-chan work.Event, event func(work.Event) E, answered func(job string, c click) E) <-chan E {
	out := make(chan E)
	e := &ear{known: map[string]bool{}, taken: map[string]bool{}}
	clicks.change(func() {
		if clicks.ears == nil {
			clicks.ears = map[*ear]bool{}
		}
		clicks.ears[e] = true
	})
	go func() {
		defer close(out)
		defer clicks.change(func() { delete(clicks.ears, e) })
		give := func(one E) {
			select {
			case out <- one:
			case <-ctx.Done(): // the sender ends with ctx as well
			}
		}
		for {
			c, is, wake := clicks.next(e)
			if is {
				give(answered(e.job, c))
				clicks.change(func() { e.told++ })
				continue
			}
			select {
			case one, more := <-in:
				if !more {
					return
				}
				if one.Kind == work.Finished || one.Kind == work.Failed {
					for q := range e.known { // only written below
						if !e.taken[q] && open(e.job, q) {
							give(event(work.Event{Kind: work.Withdrawn, Job: one.Job, Question: work.Question{ID: q}}))
						}
					}
				}
				give(event(one))
				if one.Job != "" && e.job != one.Job || one.Kind == work.Asked || one.Kind == work.Withdrawn {
					clicks.change(func() {
						e.job = cmp.Or(one.Job, e.job)
						if one.Kind == work.Asked {
							e.known[one.Question.ID] = true
						} else if one.Kind == work.Withdrawn {
							e.taken[one.Question.ID] = true
						}
					})
				}
			case <-wake:
			}
		}
	}()
	return out
}
