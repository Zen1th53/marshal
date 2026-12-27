package marshal

import (
	"cmp"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the project branch keeps of how long things took here: the tests, the silence of
// workers and the limits. Without such a figure everything goes on all the same, so nobody
// is told when one could not be kept.

// measured is one, and measures on the way how long the worker of a reply told nothing.
func (r *root) measured(w worker, one func(engines.Event) work.Event) func(engines.Event) work.Event {
	silence := r.opened.FollowSilence(r.titleOfEngine(w.engine))
	return func(e engines.Event) work.Event {
		switch e.Kind {
		case engines.KindQuestion:
			if withdrawn(e) { // it goes on without the answer
				silence.Heard()
			} else {
				silence.Waiting()
			}
		case engines.KindFinished, engines.KindFailed:
			_ = silence.End()
		case engines.KindQuiet, engines.KindWaits: // the engines branch says these, not the worker
		default:
			silence.Heard()
		}
		r.measureLimit(e, w.engine, w.account)
		return one(e)
	}
}

// measureCheck keeps how long the tests took that have just ended.
func (r *root) measureCheck() {
	last, _ := r.work.LastCheck()
	runs, _ := r.work.SavedRuns()
	for _, k := range runs {
		if c := k.Check; c != nil && (last == nil || c.At.Add(c.Took).After(last.At.Add(last.Took))) {
			last = c
		}
	}
	if last != nil && last.State != work.CheckNotRun {
		_ = r.opened.KeepTime(project.FigureCheck, last.Command, last.Took)
	}
}

// heldUp are the accounts at their limit, by engine and account. A restart forgets them: then
// a figure is missing, and none is wrong.
type heldUp struct {
	mu  sync.Mutex
	all map[[2]string]limitMet
}

type limitMet struct{ at, resets time.Time }

// measureLimit keeps how long a limit lasted, once the same account answers again. The time in
// which it was free and nobody asked it does not count, so a limit without a known end is left out.
func (r *root) measureLimit(e engines.Event, engine, account string) {
	if e.Kind != engines.KindFinished && e.Kind != engines.KindFailed {
		return
	}
	of := [2]string{engine, cmp.Or(account, r.accountOf(engine).ID)}
	r.held.mu.Lock()
	defer r.held.mu.Unlock()
	met, is := r.held.all[of]
	switch limit := e.Failed.Limit; {
	case e.Kind == engines.KindFailed && limit.Reached && !limit.Model && !limit.Resets.IsZero():
		if !is {
			met.at = time.Now()
		}
		met.resets = limit.Resets
		if r.held.all == nil {
			r.held.all = map[[2]string]limitMet{}
		}
		r.held.all[of] = met
	case e.Kind == engines.KindFinished && is:
		over := time.Now()
		if met.resets.Before(over) {
			over = met.resets
		}
		delete(r.held.all, of)
		_ = r.opened.KeepTime(project.FigureLimit, r.titleOfEngine(engine), over.Sub(met.at))
	}
}
