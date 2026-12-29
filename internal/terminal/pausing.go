package terminal

import (
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// Workers that stand still: one that waits for its first yes, for a free place or for a limit,
// and one that the user has paused. Nobody works at it, so it is not counted among what is at
// work; it can still be stopped, and Quit still ends it.

// rests reports whether nobody works at a job now.
func (k *talk) rests() bool { return k.job != nil && (k.job.paused || k.job.standing != "") }

// updateWorkClock counts overlapping waits only once, even for a job off screen.
func (w *window) updateWorkClock(k *talk) {
	t := k.turn
	if t == nil {
		return
	}
	if k.rests() || k.asking() != nil {
		if t.restingSince.IsZero() {
			t.restingSince = w.now()
		}
	} else if !t.restingSince.IsZero() {
		t.rested += max(0, w.now().Sub(t.restingSince))
		t.restingSince = time.Time{}
	}
}

// atWorkNow are those of the running ones at which somebody works.
func (w *window) atWorkNow() []*talk {
	return slices.DeleteFunc(w.running(), func(k *talk) bool { return k.rests() })
}

// pausable reports whether a worker can be paused, or let go on.
func (w *window) pausable(paused bool) bool {
	if paused {
		return w.needs.Work.Resume != nil
	}
	return w.needs.Work.Pause != nil
}

// setPaused pauses a worker or lets it go on, and then does what the page needs.
func (w *window) setPaused(run string, paused bool, then func()) {
	do := w.needs.Work.Resume
	if paused {
		do = w.needs.Work.Pause
	}
	w.later(func() func() {
		err := do(run)
		return func() {
			if err != nil {
				w.notice = sentence(err)
			} else {
				w.notice = "The worker goes on."
				if paused {
					w.notice = "The worker is paused. It keeps what it knows until you let it go on."
				}
				w.nowPaused(w.withID(run), paused)
			}
			then()
		}
	})
}

// sendAgain ends the answer of a worker that stands still, and lets it go on.
func (w *window) sendAgain(run string, then func()) {
	w.later(func() func() {
		err := w.needs.Work.SendAgain(run)
		return func() {
			w.notice = "The worker goes on."
			if err != nil {
				w.notice = sentence(err)
			}
			then()
		}
	})
}

// nowPaused notes it at once; askJobs would do so a little later.
func (w *window) nowPaused(k *talk, paused bool) {
	if k == nil {
		return
	}
	k.job.paused, w.moved = paused, w.now() // another button stands in the place of this one
	if !paused {
		k.job.standing = ""
	}
	w.updateWorkClock(k)
}

// pauseRows pause all workers at once, or let all go on. working and paused say whether there
// are any of either.
func (w *window) pauseRows(working, paused bool, then func()) []row {
	n := w.needs.Work
	var rows []row
	add := func(label string, on bool, do func() int) {
		rows = append(rows, push(label, func() {
			w.later(func() func() {
				many := do()
				return func() {
					switch {
					case many == 0:
						w.notice = "No worker was left for that."
					case on:
						w.notice = count(many, "worker is paused.", "workers are paused.")
					default:
						w.notice = count(many, "worker goes on.", "workers go on.")
					}
					w.askJobs()
					then()
				}
			})
		}))
	}
	if working && n.PauseAll != nil {
		add("Pause all workers", true, n.PauseAll)
	}
	if paused && n.ResumeAll != nil {
		add("Let all paused workers go on", false, n.ResumeAll)
	}
	return rows
}

// restingButton leads to the workers that stand still, when nothing else is to be said in the
// top line.
func (w *window) restingButton() screen.Button {
	at, n := 0, 0
	for i, k := range w.jobs {
		if k.turn != nil && k != w.at && k.rests() {
			at = i
			n++
		}
	}
	switch n {
	case 0:
		return screen.Button{}
	case 1:
		label := "A worker waits"
		if w.jobs[at].job.paused {
			label = "A worker is paused"
		}
		return screen.Button{ID: numbered(openJob, at), Label: label}
	}
	return screen.Button{ID: actions.Functions, Label: numbered("", n) + " workers wait"}
}
