package computer

import (
	"context"
	"path/filepath"
	"time"
)

// Every is the time between two readings. The rules need them this close.
const Every = 5 * time.Second

// Sample is one look at the computer. A value counts only with its Known.
type Sample struct {
	At time.Time

	CPU       string // the processor's name; may be empty
	Threads   int
	Load      [3]float64 // over 1, 5 and 15 minutes
	LoadKnown bool
	// All time the processor has counted, and how much of it was idle.
	Ticks, Idle uint64
	TicksKnown  bool

	MemoryTotal, MemoryFree uint64 // bytes; free is what programs can still get
	MemoryKnown             bool
	DiskTotal, DiskFree     uint64 // bytes, of the disk with the project
	DiskKnown               bool

	Celsius      float64 // the processor's temperature
	CelsiusKnown bool
	Heat         string // macOS gives a word: "nominal", "moderate", "heavy", "trapping", "sleeping"; "" is unknown
}

// Reading is a look with what follows from it and from those before.
type Reading struct {
	Sample
	Busy      float64 // percent of the processor used since the look before
	BusyKnown bool
	Warnings  []Warning // the most urgent first
	Begun     []Warning // those that were not there at the look before
}

// Watcher looks at the computer again and again. It is for one goroutine.
type Watcher struct {
	folder string
	heat   func(context.Context) string // asks another program; nil where there is none

	heatAt  time.Time
	word    string
	samples []Sample // of the last minutes, oldest first
	active  map[string]bool
}

// New returns a watcher that looks at the disk with this folder.
func New(folder string) *Watcher { return &Watcher{folder: folder, heat: askHeat} }

// WithoutHeat keeps the watcher from starting the program that knows the heat.
func (w *Watcher) WithoutHeat() { w.heat = nil }

// Look reads everything once. What cannot be read is unknown.
func (w *Watcher) Look(ctx context.Context) Reading {
	s := Sample{At: time.Now()}
	readSystem(&s)
	s.DiskTotal, s.DiskFree, s.DiskKnown = diskOf(filepath.Clean(w.folder))
	if w.heat != nil {
		if w.heatAt.IsZero() || s.At.Sub(w.heatAt) >= time.Minute {
			w.word, w.heatAt = w.heat(ctx), s.At
		}
		s.Heat = w.word
	}
	return w.add(s)
}

const kept = 3 * time.Minute

func (w *Watcher) add(s Sample) Reading {
	r := Reading{Sample: s}
	if n := len(w.samples); n > 0 {
		r.Busy, r.BusyKnown = busyBetween(w.samples[n-1], s)
	}
	w.samples = append(w.samples, s)
	for s.At.Sub(w.samples[0].At) > kept {
		w.samples = w.samples[1:]
	}
	now := map[string]bool{}
	for _, rule := range rules {
		if !rule.on(w.samples, w.active[rule.kind]) {
			continue
		}
		now[rule.kind] = true
		warning := Warning{Kind: rule.kind, Reason: rule.reason, Reading: rule.reading(s), Advice: rule.advice}
		r.Warnings = append(r.Warnings, warning)
		if !w.active[rule.kind] {
			r.Begun = append(r.Begun, warning)
		}
	}
	w.active = now
	return r
}

func busyBetween(a, b Sample) (float64, bool) {
	if !a.TicksKnown || !b.TicksKnown || b.Ticks <= a.Ticks || b.Idle < a.Idle || b.Idle-a.Idle > b.Ticks-a.Ticks {
		return 0, false
	}
	total, idle := b.Ticks-a.Ticks, b.Idle-a.Idle
	return 100 * float64(total-idle) / float64(total), true
}
