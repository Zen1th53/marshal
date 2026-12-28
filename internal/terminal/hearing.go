package terminal

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What was changed without this window: a result that was accepted or declined on the page,
// a worker that met a limit, a copy that was saved, a memory. What waits is counted anew,
// and the open page is read again in its place.

// changesEvery is how often that is looked for where nobody signals it. With the signal it
// is done more seldom, for what another Marshal changes in the same project.
const changesEvery, seldom = 3 * time.Second, 5

// versionEvery is how often a newer Marshal is asked for.
const versionEvery = time.Hour

func (w *window) followChanges(each time.Duration) {
	w.stream(func(ctx context.Context) {
		var changed <-chan struct{}
		if w.needs.Changed != nil {
			changed = w.needs.Changed(ctx)
		}
		every := time.NewTicker(each)
		defer every.Stop()
		if changed != nil {
			every.Reset(seldom * each)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case _, open := <-changed:
				if !open { // nobody signals any more
					changed = nil
					every.Reset(each)
				}
			case <-every.C:
			}
			w.post(w.lookAround)
		}
	})
}

func (w *window) lookAround() {
	w.refreshTree()
	if w.needs.Work.Jobs != nil && w.needs.Work.Watch != nil {
		w.askJobs() // one that has just begun is followed at once
	}
	w.askResults()
	w.lookForLast()
	w.readAgain()
	if w.crash != nil { // it can be answered in another window
		w.askCrashed()
	}
	// An offered version can be installed there. While none is, a failure to find out is not
	// remembered by anybody, so it is not asked for at every change.
	if w.newer != "" || w.now().Sub(w.versionAt) >= versionEvery {
		w.askVersion()
	}
}

// readAgain reads what the open page shows once more. Nothing of it is said: neither that
// it is being read nor that it could not be. What the user does there comes first.
func (w *window) readAgain() {
	p := w.page
	if p == nil || p.waiting || p.rereading {
		return
	}
	var get func() (func(), error)
	switch {
	case p.kind == conversationsPage && p.find.String() == "":
		get = func() (func(), error) {
			list, err := w.needs.Conversations(w.ctx, "")
			list = pinnedFirst(list)
			return func() { p.conversations = list }, err
		}
	case p.sheet != nil && p.sheet.again != nil:
		get = p.sheet.again()
	}
	if get == nil {
		return
	}
	p.rereading = true
	loads, find := p.loads, p.find.String()
	w.later(func() func() {
		put, err := get()
		return func() {
			p.rereading = false
			if err != nil || put == nil || w.page != p || p.waiting || p.loads != loads || p.find.String() != find {
				return
			}
			before := p.shown
			put()
			if !slices.EqualFunc(before, p.preview(w, w.possible()).Rows, func(a, b screen.Row) bool { return a.Label == b.Label && a.Note == b.Note }) {
				w.moved = w.now()
			}
		}
	})
}

// runs are the workers. One is taken up again while a later one goes on from it: then
// there is nothing to decide about it, until that one has ended.
func (w *window) runs() ([]Run, error) {
	all, err := w.needs.Work.Runs()
	all = slices.Clone(all)
	w.recount(all)
	// Index follow-up work once for the whole list.
	active, continued := map[string]bool{}, map[string]bool{}
	latest := map[Task]time.Time{}
	for i := range all {
		r := &all[i]
		r.Connections = slices.DeleteFunc(slices.Clone(r.Connections), func(c TreeJoin) bool {
			return strings.EqualFold(strings.TrimSuffix(oneLine(c.Text), "."), "none needed")
		})
		if r.State != RunRunning && r.Branch == "" {
			continue
		}
		if r.From != "" {
			if r.State == RunRunning {
				active[r.From] = true
			}
			if r.From != r.ID {
				continued[r.From] = true
			}
		}
		key := r.Task.key()
		if at, ok := latest[key]; !ok || r.Started.After(at) {
			latest[key] = r.Started
		}
	}
	for i := range all {
		r := &all[i]
		r.takenUp = active[r.ID]
		at, ok := latest[r.Task.key()]
		r.triedAgain = continued[r.ID] || ok && at.After(r.Started)
	}
	return all, err
}

// An unnamed task is identified by its words.
func (t Task) key() Task {
	if t.ID != "" {
		return Task{ID: t.ID}
	}
	return t
}

// earlierTry identifies a failed attempt superseded by a retry.
func (r Run) earlierTry() bool {
	return r.State == RunFailed && (r.Limit != nil || r.AccountGone) && r.Settled && r.triedAgain && !r.GoneOn && !r.takenUp
}

// met reports whether a limit or missing account needs a decision.
func (r Run) met() bool {
	return (r.Limit != nil || r.AccountGone) && !r.Settled && (r.State == RunFailed || r.State == RunStopped) && r.Branch != "" && !r.GoneOn && !r.takenUp
}

// word is how a run stands.
func (r Run) word() string {
	switch {
	case r.State == RunRunning && r.Asks:
		return "not started, it waits for your yes"
	case r.State == RunRunning && r.Paused:
		return "paused"
	case r.GoneOn:
		return "earlier version"
	case r.takenUp:
		return "being gone on with"
	case r.Reviewing && r.State != RunRunning:
		return "being reviewed"
	case r.AccountGone && r.met():
		return "needs another account"
	case r.AccountGone && r.earlierTry():
		return "earlier try, account unavailable"
	case r.met():
		return "met a limit"
	case r.earlierTry():
		return "earlier try, met a limit"
	case r.waitsCut():
		return "cut off"
	}
	return runWords[r.State]
}

// resultsButton is what waits for the user's word among the work.
func (w *window) resultsButton() screen.Button {
	blocked, gone := 0, 0
	for _, r := range w.results {
		if r.met() {
			blocked++
			if r.AccountGone {
				gone++
			}
		}
	}
	b := screen.Button{ID: pressResult}
	switch n := len(w.results); {
	case n == 0:
		return screen.Button{}
	case gone == 1 && n == 1:
		b.Label = "A worker needs another account"
	case gone == n:
		b.Label = numbered("", n) + " workers need another account"
	case blocked == 1 && n == 1:
		b.Label = "A worker met a limit"
	case blocked == n && gone == 0:
		b.Label = numbered("", n) + " workers met a limit"
	case blocked > 0:
		b.Label = numbered("", n) + " pieces of work wait for you"
	case n == 1:
		b.Label = "A result waits for you"
	default:
		b.Label = numbered("", n) + " results wait for you"
	}
	return b
}

// usedUpNow reports whether the last line says that a limit is used up.
func (w *window) usedUpNow() bool { return strings.Contains(" "+w.limits, " 0% left") }

const (
	afterReset = time.Second // how much later than the end of a limit it is asked again
	oldFigure  = time.Second // and how soon where the list knows better already
)

// watchReset asks for the limits again as soon as the one that is used up is free, and not
// only at the next minute. The list knows when that is. When nothing in it is used up, the
// figure in the last line is an old one.
func (w *window) watchReset() {
	if w.resetting || !w.usedUpNow() || w.needs.LimitList == nil {
		return
	}
	w.resetting = true
	w.later(func() func() {
		all, err := w.needs.LimitList(w.ctx)
		return func() {
			next, found := w.now().Add(oldFigure), false
			for _, l := range all {
				if l.Used < 99.5 {
					continue
				}
				if l.Resets.IsZero() {
					w.resetting = false // nobody knows; the next minute tells
					return
				}
				if at := l.Resets.Add(afterReset); !found || at.Before(next) {
					next, found = at, true
				}
			}
			if err != nil || len(all) == 0 {
				w.resetting = false
				return
			}
			wait := max(next.Sub(w.now()), oldFigure)
			w.stream(func(ctx context.Context) {
				select {
				case <-ctx.Done():
				case <-time.After(wait):
				}
				w.post(func() { w.resetting = false; w.askLimits() })
			})
		}
	})
}
