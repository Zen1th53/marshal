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
	case w.cols < 30 || w.rows < 10: // the question would not fit
		w.leaving = true
		return
	case w.needs.Work.Runs == nil:
		w.quitWith(0, true)
		return
	case w.counting:
		return
	}
	w.counting = true
	var here []string
	for _, k := range w.jobs {
		if k.turn != nil && k.job.what == "build" {
			here = append(here, k.job.id)
		}
	}
	w.later(func() func() {
		found := make(chan int, 1)
		go func() {
			defer w.closeOnPanic()
			found <- w.runsBeside(here)
		}()
		more, known := 0, true
		select {
		case more = <-found:
		case <-time.After(askWait):
			known = false
		}
		return func() { w.counting = false; w.quitWith(more, known) }
	})
}

// runsBeside counts the workers of this Marshal that this window did not start.
// One that cannot be watched runs in another Marshal, and goes on there.
func (w *window) runsBeside(here []string) int {
	all, _ := w.needs.Work.Runs()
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
		n++
	}
	return n
}

// quitWith leaves, or asks when something is at work.
func (w *window) quitWith(workers int, known bool) {
	replies, waiting := 0, w.queue.Len() // what somebody else keeps is not in it
	for _, k := range w.jobs {
		if k.turn != nil {
			workers++
		}
	}
	if w.main.turn != nil {
		replies++
	}
	for _, o := range w.others {
		if o.id != w.main.conversation {
			replies++
		}
	}
	if known && workers+replies+waiting == 0 {
		w.leaving = true
		return
	}
	some := func(n int, one, more string) []string {
		if n == 0 {
			return nil
		}
		return []string{count(n, one, more)}
	}
	w.quitting = w.openSheet(&sheet{title: "Quit Marshal?", back: w.closePage, rows: func(width int) []row {
		var rows []row
		for _, s := range slices.Concat(some(workers, "piece of work is still being done.", "pieces of work are still being done."),
			some(replies, "reply is still coming.", "replies are still coming."),
			some(waiting, "message has not been sent yet and would be lost.", "messages have not been sent yet and would be lost.")) {
			rows = append(rows, words(s, screen.Normal, 0, width)...)
		}
		if !known {
			rows = append(rows, words("It could not be found out in time whether workers are at work.", screen.Normal, 0, width)...)
		}
		all := func() { w.leaving, w.ends = true, true }
		if !w.needs.WorkGoesOn {
			rows = append(rows, words("Quit ends all of it.", screen.Quiet, 0, width)...)
			return append(rows, gap(), push("Stay", w.closePage), push("Stop everything and quit", all))
		}
		label := "Close this window"
		if !known || workers+replies > 0 {
			label += ", the work goes on"
			rows = append(rows, words("The work goes on when you close this window. It is here again when you open Marshal in this folder.", screen.Quiet, 0, width)...)
		}
		rows = append(rows, gap(), push("Stay", w.closePage), push(label, func() { w.leaving = true }))
		if w.needs.End != nil {
			rows = append(rows, push("Stop everything and quit", all))
		}
		return rows
	}})
}
