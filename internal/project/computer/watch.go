package computer

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/project/computer/disks"
	"github.com/Zen1th53/marshal/internal/project/computer/drives"
	"github.com/Zen1th53/marshal/internal/project/computer/graphics"
	"github.com/Zen1th53/marshal/internal/project/computer/own"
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
	Slowed       uint64 // how often it slowed itself down against the heat since the start
	SlowedKnown  bool
	Heat         string // macOS gives a word: "nominal", "moderate", "heavy", "trapping", "sleeping"; "" is unknown
}

// Reading is a look with what follows from it and from those before.
type Reading struct {
	Sample
	Devices
	Busy      float64 // percent of the processor used since the look before
	BusyKnown bool
	Warnings  []Warning // the most urgent first
	Begun     []Warning // those that were not there at the look before
}

// Watcher looks at the computer again and again. It is for one goroutine.
type Watcher struct {
	// Guard is what the user chose now; nil is Usual. It is asked at every look.
	Guard func() Guard

	folder string
	heat   func(context.Context) string // asks another program; nil where there is none
	cards  *graphics.Reader
	own    *own.Reader

	drivesAt time.Time
	drives   []drives.Drive

	heatAt  time.Time
	word    string
	samples []Sample // of the last minutes, oldest first
	active  map[string]bool
}

// New returns a watcher that looks at the disk with this folder.
func New(folder string) *Watcher {
	return &Watcher{folder: folder, heat: askHeat, cards: graphics.New(), own: own.New()}
}

// WithoutPrograms keeps the watcher from starting the system's own programs, which
// know what no file tells.
func (w *Watcher) WithoutPrograms() {
	w.heat = nil
	w.cards.WithoutPrograms()
	w.own.WithoutPrograms()
}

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
	if w.drivesAt.IsZero() || s.At.Sub(w.drivesAt) >= time.Minute { // a drive that is asked too often does not come to rest
		w.drives, w.drivesAt = drives.Read(), s.At
	}
	d := Devices{Disks: disks.List(w.folder), Cards: w.cards.Read(ctx), Drives: w.drives}
	d.Own, d.OwnKnown = w.own.Read(ctx)
	return w.add(s, d)
}

const kept = 3 * time.Minute

func (w *Watcher) add(s Sample, d Devices) Reading {
	r := Reading{Sample: s, Devices: d}
	if n := len(w.samples); n > 0 {
		r.Busy, r.BusyKnown = busyBetween(w.samples[n-1], s)
	}
	w.samples = append(w.samples, s)
	for s.At.Sub(w.samples[0].At) > kept {
		w.samples = w.samples[1:]
	}
	guard := Usual
	if w.Guard != nil {
		guard = w.Guard().Sound()
	}
	var all []found
	for _, rule := range rules {
		if rule.on(w.samples, w.active[rule.kind], guard) {
			all = append(all, found{rule.kind, Warning{Kind: rule.kind, Reason: rule.reason, Reading: rule.reading(w.samples), Advice: rule.advice}})
		}
	}
	all = append(all, d.ofDevices(w.active, guard.Off)...)
	slices.SortStableFunc(all, func(a, b found) int {
		return slices.Index(urgency, a.Kind) - slices.Index(urgency, b.Kind)
	})
	now := map[string]bool{}
	for _, one := range all {
		now[one.key] = true
		r.Warnings = append(r.Warnings, one.Warning)
		if !w.active[one.key] {
			r.Begun = append(r.Begun, one.Warning)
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
