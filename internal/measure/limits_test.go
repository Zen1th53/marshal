package measure

import (
	"testing"
	"time"
)

var limitStart = time.Now()

func at(d time.Duration) Moment { return Moment{At: limitStart.Add(d)} }

func enough(left int) bool { return left > 0 }

func read(l *LimitWaits, home string, d time.Duration, left int) []Recovery {
	return l.Read("codex", home, limitStart.Add(d), at(d), func(string) (int, bool) { return left, left >= 0 }, enough)
}

var key = LimitKey{Provider: "codex", Model: "synthetic-model", Home: "a"}

func TestLimitProvenOverByAReading(t *testing.T) {
	var l LimitWaits
	l.Hit(key, at(-time.Minute), at(0))
	for _, step := range []struct {
		home string
		at   time.Duration
		left int
	}{
		{"a", -time.Minute, 0},     // written before the limit
		{"a", time.Minute, 40},     // room, but no room was never reported: a report can be behind
		{"a", 2 * time.Minute, -1}, // unknown
		{"a", 50 * time.Minute, 0},
		{"b", 55 * time.Minute, 90}, // another account
	} {
		if got := read(&l, step.home, step.at, step.left); len(got) != 0 {
			t.Fatalf("%+v ended the limit: %+v", step, got)
		}
	}
	got := read(&l, "a", time.Hour, 100)
	if len(got) != 1 || got[0] != (Recovery{key, time.Hour, 10 * time.Minute, RecoveredByReading}) {
		t.Fatalf("recovery %+v", got)
	}
	if got := read(&l, "a", 2*time.Hour, 100); len(got) != 0 {
		t.Fatalf("one limit ended twice: %+v", got)
	}
}

// A report of no room that is read late shows only when it was written.
func TestLimitReportReadLate(t *testing.T) {
	var l LimitWaits
	l.Hit(key, at(-time.Minute), at(0))
	report := func(written, now time.Duration, left int) []Recovery {
		return l.Read("codex", "a", limitStart.Add(written), at(now), func(string) (int, bool) { return left, true }, enough)
	}
	report(10*time.Minute, 30*time.Minute, 0)
	if got := report(time.Hour, time.Hour, 100); len(got) != 1 || got[0].Within != 50*time.Minute {
		t.Fatalf("recovery %+v", got)
	}
}

func TestLimitProvenOverByAWorker(t *testing.T) {
	var l LimitWaits
	l.Hit(key, at(-time.Minute), at(0))
	other := key
	other.Model = "another-model"
	if r, ok := l.Worked(other, at(time.Hour)); ok {
		t.Fatalf("another model's work ended the limit: %+v", r)
	}
	if r, ok := l.Worked(key, at(-time.Second)); ok {
		t.Fatalf("a worker from before the limit ended it: %+v", r)
	}
	if r, ok := l.Worked(key, at(time.Hour)); !ok || r != (Recovery{key, time.Hour, time.Hour, RecoveredByWorker}) {
		t.Fatalf("recovery %+v, %v", r, ok)
	}
}

func TestLimitHitAgain(t *testing.T) {
	var l LimitWaits
	l.Hit(key, at(-time.Minute), at(0))
	// Another worker of the same time: the same limit.
	l.Hit(key, at(-time.Minute), at(time.Second))
	// A later one: the first limit may have ended unseen in between.
	l.Hit(key, at(time.Hour), at(2*time.Hour))
	if r, ok := l.Worked(key, at(3*time.Hour)); ok {
		t.Fatalf("a limit with an unknown start was measured: %+v", r)
	}
	// The next one is measured again.
	l.Hit(key, at(3*time.Hour), at(4*time.Hour))
	read(&l, "a", 5*time.Hour, 0)
	// The provider itself said that the limit is still in force.
	l.Hit(key, at(5*time.Hour), at(6*time.Hour))
	if r, ok := l.Worked(key, at(8*time.Hour)); !ok || r.Waited != 4*time.Hour || r.Within != 3*time.Hour {
		t.Fatalf("recovery %+v, %v", r, ok)
	}
}

func TestLimitCountsTheComputersSleep(t *testing.T) {
	var l LimitWaits
	l.Hit(key, at(-time.Minute), Moment{At: limitStart, Slept: time.Hour})
	later := Moment{At: limitStart.Add(time.Minute), Slept: 5 * time.Hour}
	if r, ok := l.Worked(key, later); !ok || r.Waited != 4*time.Hour+time.Minute {
		t.Fatalf("recovery %+v, %v", r, ok)
	}
	// Readings of the same total differ slightly.
	l.Hit(key, at(-time.Minute), Moment{At: limitStart, Slept: 150})
	if r, ok := l.Worked(key, Moment{At: limitStart.Add(time.Minute), Slept: 20}); !ok || r.Waited != time.Minute {
		t.Fatalf("recovery %+v, %v", r, ok)
	}
	l.Hit(key, at(-time.Minute), at(0))
	later.Slept = -1
	if r, ok := l.Worked(key, later); ok {
		t.Fatalf("measured without knowing the sleep: %+v", r)
	}
}

func TestLimitsWaitedForAreBounded(t *testing.T) {
	var l LimitWaits
	for i := range maxLimitWaits * 2 {
		k := key
		k.Model = string(rune('a' + i))
		l.Hit(k, at(-time.Minute), at(0))
	}
	if len(l.open) != maxLimitWaits {
		t.Fatalf("%d open", len(l.open))
	}
	// A new Marshal knows of no limit, so it measures none.
	var fresh LimitWaits
	if r, ok := fresh.Worked(key, at(time.Hour)); ok {
		t.Fatalf("measured without a start: %+v", r)
	}
}
