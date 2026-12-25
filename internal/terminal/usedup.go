package terminal

import (
	"context"
	"slices"
	"strings"
	"time"
)

// A limit that is known to be used up. The figures come from the sessions that are open, and
// one of them can still tell what it knew before a worker met the limit. So until the limit is
// free again, nothing here says that there is room.

type knownLimit struct {
	until time.Time
	met   time.Time // when work or a reply met it
}

// meets notes that a limit of an engine is used up. One of a single model says nothing about
// the figures, and one without a time could never be taken back.
func (w *window) meets(l *UsedUp, at time.Time) {
	if l == nil || l.Model || l.Engine == "" || !l.Until.After(w.now()) || at.Before(w.worked[l.Engine]) || !l.Until.After(w.used[l.Engine].until) {
		return
	}
	if w.used == nil {
		w.used = map[string]knownLimit{}
	}
	w.used[l.Engine] = knownLimit{until: l.Until, met: at}
	wait := l.Until.Sub(w.now()) + afterReset
	w.stream(func(ctx context.Context) {
		select {
		case <-ctx.Done():
		case <-time.After(wait):
			w.post(w.askLimits)
		}
	})
}

// works notes that an engine has answered to the end, so its limit has room again, as after
// a change of the account.
func (w *window) works(engine string) { w.workedAt(engine, w.now()) }

func (w *window) workedAt(engine string, at time.Time) {
	if w.worked == nil {
		w.worked = map[string]time.Time{}
	}
	if at.After(w.worked[engine]) {
		w.worked[engine] = at
	}
	if !w.used[engine].met.After(at) {
		delete(w.used, engine)
	}
}

// usedUp is a limit of an engine that is used up now.
func (w *window) usedUp(engine string) (knownLimit, bool) {
	l, known := w.used[engine]
	return l, known && l.until.After(w.now())
}

// limitsNow is what is left of the limits, with shorter ways to say it. For an engine whose
// limit is used up it says that, where the figures do not.
func (w *window) limitsNow() (text string, shorter []string) {
	parts := slices.DeleteFunc(strings.Split(w.limits, between), func(s string) bool { return s == "" })
	var engines []string
	for id := range w.used {
		engines = append(engines, id)
	}
	slices.Sort(engines)
	var said, brief []string
	for _, id := range engines {
		l, now := w.usedUp(id)
		name := w.engineTitle(id)
		of := func(part string) bool { return strings.HasPrefix(part, name+" ") }
		if !now || name == "" || slices.ContainsFunc(parts, func(s string) bool { return of(s) && strings.HasSuffix(s, " 0% left") }) {
			continue
		}
		parts = slices.DeleteFunc(parts, of)
		said = append(said, name+" limit used up until "+w.clock(l.until))
		brief = append(brief, name+" limit used up")
	}
	if len(said) == 0 {
		return w.limits, shorterLimits(w.limits)
	}
	return strings.Join(append(slices.Clone(said), parts...), between), []string{strings.Join(said, between), strings.Join(brief, between)}
}

// engineOf is the ID of the engine that a turn was given to, "" when it is not known.
func (w *window) engineOf(k *talk, t *turn) string {
	switch {
	case k.job != nil:
		return k.job.with.EngineID
	case t.by != nil:
		return t.by.choice.EngineID
	}
	return w.present().EngineID
}
