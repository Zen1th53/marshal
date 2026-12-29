package terminal

import (
	"context"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// A click on Quit, and Ctrl+C where there is nothing to stop, ask first when
// something would end with the window.

// askWait is how long the list of the workers may take before the question comes
// without it.
const askWait = 1500 * time.Millisecond

func (w *window) quit() {
	switch {
	case w.quitting != nil && w.page == w.quitting:
		return // it is asked already, and its buttons answer
	case w.needs.Work.Runs == nil && w.needs.Busy == nil:
		w.quitWith(0, true, false)
		return
	case w.counting:
		return
	}
	w.counting = true
	var here []string
	var unnamed []time.Time // when those began that have no ID yet
	for _, k := range w.jobs {
		if k.turn != nil && k.job.what == "build" && !k.job.told {
			unnamed = append(unnamed, k.turn.since)
		} else if k.turn != nil && k.job.what == "build" {
			here = append(here, k.job.id)
		}
	}
	w.later(func() func() {
		type activity struct {
			workers int
			busy    bool
			unknown bool
		}
		found := make(chan activity, 1)
		go func() {
			defer w.closeOnPanic()
			var a activity
			if w.needs.Work.Runs != nil {
				a.workers, a.unknown = w.runsBeside(here, unnamed)
			}
			a.busy = w.needs.Busy != nil && w.needs.Busy()
			found <- a
		}()
		var more activity
		known := true
		select {
		case more = <-found:
			known = !more.unknown
		case <-time.After(askWait):
			known = false
		}
		return func() { w.counting = false; w.quitWith(more.workers, known, more.busy) }
	})
}

// runsBeside counts the workers of this Marshal that this window did not start.
// One that cannot be watched runs in another Marshal, and goes on there. A worker of this
// window gets its ID with its first event only, and the list can have it before that: as
// many as are unnamed are taken for those, but none that began earlier.
func (w *window) runsBeside(here []string, unnamed []time.Time) (workers int, unknown bool) {
	all, err := w.needs.Work.Runs()
	n := 0
	for _, r := range all {
		if r.State != RunRunning || slices.Contains(here, r.ID) {
			continue
		}
		if w.needs.Work.Watch != nil {
			ctx, cancel := context.WithCancel(w.ctx)
			events, ok := w.needs.Work.Watch(ctx, r.ID)
			cancel()
			if !ok {
				continue
			}
			go func() {
				for range events { // it is read to its end, as promised
				}
			}()
		}
		if at := slices.IndexFunc(unnamed, func(began time.Time) bool { return r.Started.IsZero() || !r.Started.Before(began) }); at >= 0 {
			unnamed = slices.Delete(unnamed, at, at+1)
			continue
		}
		n++
	}
	return n, err != nil
}

// quitWith leaves, or asks when something is at work.
func (w *window) quitWith(workers int, known, busy bool) {
	replies, waiting := 0, w.queue.Len() // what somebody else keeps is not in it
	for _, k := range w.jobs {
		if k.turn != nil {
			workers++
		}
	}
	workers += len(w.early) // they are ordered, and begin as soon as there is an engine
	if w.main.turn != nil {
		replies++
	}
	for _, o := range w.others {
		if o.id != w.main.conversation || w.main.turn == nil {
			replies++
		}
	}
	running := busy || !known || workers+replies > 0 || w.tree != nil && (w.tree.cancel != nil || w.tree.joiningNow > 0)
	pending := len(w.queueing) > 0
	if !running && waiting == 0 && !pending {
		w.leaving = true
		return
	}
	some := func(n int, one, more string) []string {
		if n == 0 {
			return nil
		}
		return []string{count(n, one, more)}
	}
	w.quitWarning = "Quit stops work."
	if pending {
		w.quitWarning = "Quit may lose changes."
	}
	if waiting > 0 {
		w.quitWarning = "Quit loses unsent messages."
		if running {
			w.quitWarning = "Quit stops work and loses unsent messages."
		}
	}
	w.quitting = w.openSheet(&sheet{title: "Quit Marshal?", back: w.closePage, rows: func(width int) []row {
		var rows []row
		for _, s := range slices.Concat(some(workers, "piece of work is still being done.", "pieces of work are still being done."),
			some(replies, "reply is still coming.", "replies are still coming."),
			some(waiting, "message has not been sent yet and would be lost.", "messages have not been sent yet and would be lost.")) {
			rows = append(rows, words(s, screen.Normal, 0, width)...)
		}
		if pending {
			rows = append(rows, words("A change to waiting messages may be lost.", screen.Normal, 0, width)...)
		}
		if !known {
			rows = append(rows, words("Marshal could not check whether workers are at work.", screen.Normal, 0, width)...)
		}
		if running {
			rows = append(rows, words("Closing Marshal stops the work that is running.", screen.Normal, 0, width)...)
		}
		return append(rows, gap(), push("Stay", w.closePage), push("Stop everything and quit", func() { w.leaving = true }))
	}})
}
