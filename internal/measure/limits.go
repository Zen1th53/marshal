package measure

import (
	"sync"
	"time"
)

// maxLimitWaits bounds the limits waited for at one time.
const maxLimitWaits = 64

// LimitKey names what a limit applies to. Home is an opaque code of the
// provider's sign-in, so room on another account is never taken for the end
// of this one's limit. It stays in memory.
type LimitKey struct{ Provider, Model, Home string }

// Moment is a point in time, with how long the computer had slept in total by
// then (negative when unknown). A limit goes on while the computer sleeps, but
// the monotonic clock does not.
type Moment struct {
	At    time.Time
	Slept time.Duration
}

// since is the real time from earlier to m, or false when it is unknown.
func (m Moment) since(earlier Moment) (time.Duration, bool) {
	if m.Slept < 0 || earlier.Slept < 0 {
		return 0, false
	}
	// The total never falls, but two readings of it differ by some nanoseconds.
	d := m.At.Sub(earlier.At) + max(m.Slept-earlier.Slept, 0)
	return d, d >= 0
}

// How the end of a limit was proven.
const (
	// RecoveredByReading means the provider reported no room after the limit
	// and later reported room.
	RecoveredByReading = "reading"
	// RecoveredByWorker means a worker launched after the limit finished its
	// work with the same model.
	RecoveredByWorker = "worker"
)

// Recovery is a limit that was proven to have ended.
type Recovery struct {
	Key LimitKey
	// Waited is the time from the limit to the proof that it had ended. The
	// limit ended at most Within before that proof.
	Waited, Within time.Duration
	By             string
}

type limitWait struct {
	hit, lastSpent Moment
	spent          bool // the provider itself has reported no room since
	unclear        bool // the start of the limit in force is not known
}

// LimitWaits follows providers from a limit until it is proven to be over. A
// stated reset time is not proof, and neither is the end of a pause that
// Marshal chose. The zero value is ready to use. Nothing is kept across a
// restart: a limit whose start was not seen is not measured.
type LimitWaits struct {
	mu   sync.Mutex
	open map[LimitKey]limitWait
}

// Hit records that an attempt launched at launched ran into a limit.
func (l *LimitWaits) Hit(key LimitKey, launched, now Moment) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, waiting := l.open[key]
	switch {
	case waiting && !launched.At.After(w.hit.At):
		return // Another worker of the same time met the same limit.
	case waiting && w.spent:
		return // Still the same limit: the provider reported no room since.
	case waiting:
		// The first limit may have ended unseen before this one began.
		w.unclear = true
	case len(l.open) >= maxLimitWaits:
		return
	default:
		w = limitWait{hit: now}
	}
	if l.open == nil {
		l.open = map[LimitKey]limitWait{}
	}
	l.open[key] = w
}

// Worked records that an attempt launched at launched finished its work, and
// returns the recovery this proves, if any.
func (l *LimitWaits) Worked(key LimitKey, launched Moment) (Recovery, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, ok := l.open[key]
	if !ok || !launched.At.After(w.hit.At) || w.spent && !launched.At.After(w.lastSpent.At) {
		return Recovery{}, false
	}
	return l.closeLocked(key, w, launched, RecoveredByWorker)
}

// Read records a provider's own report, written at reported and read at now.
// left returns the percent left for a model as the report states it, and room
// whether that is enough to work with.
func (l *LimitWaits) Read(provider, home string, reported time.Time, now Moment, left func(model string) (int, bool), room func(left int) bool) []Recovery {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Recovery
	for key, w := range l.open {
		if key.Provider != provider || key.Home != home || !reported.After(w.hit.At.Round(0)) {
			continue // Another account, or a report from before the limit.
		}
		percent, known := left(key.Model)
		switch {
		case !known:
		case !room(percent):
			// The limit was in force when the report was written, not when it
			// was read. A report's date counts the computer's sleep.
			w.spent, w.lastSpent = true, now
			w.lastSpent.At = now.At.Add(-max(now.At.Round(0).Sub(reported.Round(0)), 0))
			l.open[key] = w
		case w.spent:
			if r, ok := l.closeLocked(key, w, now, RecoveredByReading); ok {
				out = append(out, r)
			}
			// Room without an earlier report of no room proves nothing: a report
			// can be behind, and some limits are not in it.
		}
	}
	return out
}

func (l *LimitWaits) closeLocked(key LimitKey, w limitWait, proof Moment, by string) (Recovery, bool) {
	delete(l.open, key)
	waited, ok := proof.since(w.hit)
	if !ok || w.unclear {
		return Recovery{}, false
	}
	within := waited
	if w.spent {
		if within, ok = proof.since(w.lastSpent); !ok {
			return Recovery{}, false
		}
	}
	return Recovery{Key: key, Waited: waited, Within: within, By: by}, true
}
