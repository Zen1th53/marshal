package terminal

import (
	"context"
	"slices"
	"strings"
)

// Work can be ordered before the engines are known. Every such order waits, and all of
// them go out in their order as soon as there is an engine.

const (
	waitsForEngine = "The engines are still being looked for. The work begins as soon as one is there."
	noEngine       = "No engine is ready for this yet."
)

// earlyOrder is an order that waits.
type earlyOrder struct {
	job    job
	order  string
	files  []File
	with   *pick
	page   *page // where it was given
	stream func(context.Context, Choice) <-chan Event
}

// same reports whether it is one order that was given twice, also on a page that was
// opened again.
func (e earlyOrder) same(o earlyOrder) bool {
	a, b := e.job, o.job
	return a.what == b.what && a.id == b.id && a.run == b.run && a.task == b.task && a.mends == b.mends &&
		e.order == o.order && slices.Equal(e.files, o.files)
}

// startJob begins a job and shows it. Without an engine it says so; while the engines are
// still being looked for the order waits for them. Given again it keeps its place.
func (w *window) startJob(j job, order string, files []File, with *pick, stream func(context.Context, Choice) <-chan Event) {
	c := with.now(w)
	if c.EngineID == "" && w.listing > 0 || len(w.early) > 0 { // none overtakes one that waits
		e := earlyOrder{j, order, files, with, w.page, stream}
		if at := slices.IndexFunc(w.early, e.same); at >= 0 {
			w.early[at] = e
		} else {
			w.early = append(w.early, e)
		}
		w.notice = waitsForEngine
		return
	}
	if c.EngineID == "" {
		w.notice = noEngine
		return
	}
	j.with, j.permission = c, c.Permission
	w.beginJob(j, order, files, func(ctx context.Context) <-chan Event { return stream(ctx, c) })
	if j.draft != "" && w.written() == j.draft {
		w.emptyBox()
	}
}

// beginEarly begins what waits, as soon as there is an engine, or says that there is none.
// An order also waits for the settings to tell the engine that is usual for it. A page on
// which the user does something else by now stays open.
func (w *window) beginEarly() {
	if len(w.early) == 0 || len(w.engines) == 0 && w.listing > 0 || w.removalPending() ||
		slices.ContainsFunc(w.early, func(e earlyOrder) bool { return e.with.asking && !e.with.touched }) {
		return
	}
	all := w.early
	w.early = nil
	if w.notice == waitsForEngine {
		w.notice = ""
	}
	var none []earlyOrder
	var before chan struct{} // closed when the order before has gone out
	for _, e := range all {
		if e.with.now(w).EngineID == "" {
			none = append(none, e)
			continue
		}
		previous, gone := before, make(chan struct{})
		before = gone
		e.job.aside = w.page != nil && w.page != e.page
		w.startJob(e.job, e.order, e.files, e.with, func(ctx context.Context, c Choice) <-chan Event {
			if previous != nil {
				select {
				case <-previous:
				case <-ctx.Done(): // it does not go out, and the next one waits for those before
					go func() { <-previous; close(gone) }()
					return nil
				}
			}
			defer close(gone)
			if ctx.Err() != nil {
				return nil
			}
			return e.stream(ctx, c)
		})
		if e.job.aside {
			w.notice = oneLine(e.job.title) + " has begun."
		}
	}
	if len(none) > 0 {
		w.notBegun(none)
	}
}

// notBegun says that there is no engine for these. The page with the words of the last one
// comes back when no other is open and no message is being written; the others are named.
func (w *window) notBegun(none []earlyOrder) {
	last := none[len(none)-1]
	if said := w.written(); w.page == nil && (said == "" || said == last.job.draft) {
		w.page, w.boxed, w.moved = last.page, false, w.now()
	}
	var names []string
	for _, e := range none {
		if e.page != w.page {
			names = append(names, oneLine(e.job.title))
		}
	}
	w.notice = noEngine
	if len(names) > 0 {
		w.notice += " Not begun: " + strings.Join(names, ", ") + "."
	}
}
