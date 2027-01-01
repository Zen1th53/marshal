package computer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	often     = 5 * time.Second  // while the page is open
	seldom    = 30 * time.Second // for the warnings
	watched   = 2 * time.Minute
	nobodyFor = 15 * time.Second
)

// Needs is what the page of this computer needs from outside. It may be nil: then
// the page says that it has no reading.
type Needs struct {
	Helpers func() int // active helpers reported by the engines now
	// Read measures this computer now. It is asked every five seconds while the
	// page is open, and every thirty seconds otherwise.
	Read func(ctx context.Context) (Reading, error)
	// Running are the Marshals that run on this computer now, also this one. Figures are
	// what was measured in this project. Both are asked together with Read, and only shown;
	// each may be nil. What comes with an error is shown all the same.
	Running func() ([]Running, error)
	Figures func() ([]Figure, error)
}

// Running is a Marshal that runs on this computer.
type Running struct {
	Folder  string
	Name    string // of the folder
	Started time.Time
	Self    bool // it is this one
	Same    bool // it has the same project open
}

// The kinds of a Figure.
const (
	FigureCheck   = "check"   // how long a check of the project took
	FigureSilence = "silence" // how long a worker told nothing
	FigureLimit   = "limit"   // how long an engine could not work because of its limit
	FigureMemory  = "memory"  // the most memory that was held at once
)

// Figure sums up the last measurements of one thing. Usual and Most are bytes for memory
// and nanoseconds for everything else.
type Figure struct {
	Kind        string
	About       string // the check or the engine, in words for the screen
	Count       int
	Usual, Most int64
}

// Reading is one measurement. A nil figure is one that the computer does not tell.
type Reading struct {
	At          time.Time // zero is now
	Load        *float64  // one minute
	Threads     int       // logical cores
	Processor   *float64  // percent in use
	Temperature *float64  // °C
	Memory      *Space
	Disk        *Space // of the project's folder
	// What is too much for this computer, decided where it is measured.
	Hot, MemoryLow, DiskLow bool
	// Heat stands for the degrees where the computer does not tell them: "normal",
	// "raised" or "high"; empty is not known.
	Heat     string
	Warnings []Warning // the most urgent first; empty leaves the words to the page
	Source   string    // where the figures come from, in a few words
	// Devices are the other disks, the graphics cards and the drives with their heat.
	Devices []Device
}

// Device is a disk, a graphics card or a drive. A nil figure is one that it does not tell.
type Device struct {
	Name        string   // "RTX 4090", or where a disk is: "/Volumes/Films"
	Note        string   // what it is used for, such as "The system is on it"; may be empty
	Busy        *float64 // percent
	Temperature *float64 // °C
	Space       *Space   // of a disk, or of the memory of a card
}

// Warning is a thing to tell the user. It holds nothing back.
type Warning struct {
	Kind    string // "hot", "memory", "disk" or "load"
	Reason  string // a few words
	Reading string // what was measured
	Advice  string // one sentence
}

// Space is something that fills up, in bytes.
type Space struct{ Used, Total int64 }

func (s *Space) percent() any {
	if s == nil || s.Total <= 0 {
		return nil
	}
	return int(100 * float64(s.Used) / float64(s.Total))
}

type fields = map[string]any

// Page keeps the readings of the last two minutes.
type Page struct {
	needs Needs
	loop  sync.WaitGroup
	wake  chan struct{}

	mu       sync.Mutex
	readings []Reading
	running  []Running
	figures  []Figure
	unread   string    // one sentence when not all of these two could be read
	asked    time.Time // when the open page asked last
	trouble  string
}

// New makes the page.
func New(needs Needs) *Page { return &Page{needs: needs, wake: make(chan struct{}, 1)} }

// Begin measures until ctx ends. changed is called for the first reading, for a
// warning or another Marshal that comes or goes, and every thirty seconds: the open page asks for
// what is between.
func (p *Page) Begin(ctx context.Context, changed func()) {
	if p.needs.Read == nil {
		return
	}
	p.loop.Add(1)
	go func() {
		defer p.loop.Done()
		var told time.Time
		var warned string
		for ctx.Err() == nil {
			r, err := p.needs.Read(ctx)
			now := time.Now()
			others := p.look()
			if warns := p.keep(r, err, now); others || warns != warned || now.Sub(told) >= seldom {
				warned, told = warns, now
				changed()
			}
			p.rest(ctx, now)
		}
	}()
}

// look reads what else runs and what was measured in the project, and reports whether other
// Marshals run than before.
func (p *Page) look() bool {
	var running []Running
	var figures []Figure
	var failed error
	if p.needs.Running != nil {
		running, failed = p.needs.Running()
	}
	if p.needs.Figures != nil {
		all, err := p.needs.Figures()
		figures, failed = all, errors.Join(failed, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	fresh := !slices.EqualFunc(p.running, running, func(a, b Running) bool {
		when := a.Started.Equal(b.Started)
		a.Started = b.Started
		return when && a == b
	})
	p.running, p.figures, p.unread = running, figures, ""
	if failed != nil {
		p.unread = "What else runs here, or what was measured in this project, could not all be read."
	}
	return fresh
}

func (p *Page) keep(r Reading, err error, now time.Time) (warns string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.trouble = ""
	if err != nil {
		// An earlier figure must not stand there as if it were true now.
		p.readings, p.trouble = nil, "This computer could not be measured."
		return "trouble"
	}
	if r.At.IsZero() {
		r.At = now
	}
	p.readings = append(p.readings, r)
	for len(p.readings) > 2 && r.At.Sub(p.readings[1].At) > watched {
		p.readings = p.readings[1:]
	}
	warns = fmt.Sprint(r.Hot, r.MemoryLow, r.DiskLow, r.Heat)
	for _, w := range r.Warnings {
		warns += " " + w.Kind
	}
	return warns
}

// rest waits until the next reading is due. Opening the page cuts it short.
func (p *Page) rest(ctx context.Context, since time.Time) {
	for {
		p.mu.Lock()
		due := seldom
		if time.Since(p.asked) < nobodyFor {
			due = often
		}
		p.mu.Unlock()
		left := due - time.Since(since)
		if left <= 0 {
			return
		}
		timer := time.NewTimer(left)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			return
		case <-p.wake:
			timer.Stop()
		}
	}
}

// Wait returns when nothing is measured any more.
func (p *Page) Wait() { p.loop.Wait() }

// System is the last reading in the form the pages draw.
func (p *Page) System() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.readings) == 0 {
		return fields{"trouble": p.trouble}
	}
	history := []fields{}
	for _, r := range p.readings {
		history = append(history, fields{"at": r.At.UTC().Format(time.RFC3339Nano), "cpuPct": whole(r.Processor), "memPct": r.Memory.percent(), "tempC": whole(r.Temperature)})
	}
	r := p.readings[len(p.readings)-1]
	last := history[len(history)-1]
	out := fields{"at": last["at"], "cpuPct": last["cpuPct"], "memPct": last["memPct"], "tempC": last["tempC"], "diskPct": r.Disk.percent(),
		"history": history, "thermalGuard": r.Hot, "lowMemory": r.MemoryLow, "lowDisk": r.DiskLow, "source": r.Source, "heat": r.Heat}
	warnings := []fields{}
	for _, w := range r.Warnings {
		warnings = append(warnings, fields{"kind": w.Kind, "reason": w.Reason, "reading": w.Reading, "advice": w.Advice})
	}
	out["warnings"] = warnings
	devices := []fields{}
	for _, d := range r.Devices {
		one := fields{"name": d.Name, "note": d.Note, "busyPct": whole(d.Busy), "tempC": whole(d.Temperature)}
		if d.Space != nil {
			one["space"] = fields{"used": d.Space.Used, "total": d.Space.Total}
		}
		devices = append(devices, one)
	}
	out["devices"] = devices
	running := []fields{}
	for _, m := range p.running {
		running = append(running, fields{"folder": m.Folder, "name": m.Name, "started": m.Started, "self": m.Self, "same": m.Same})
	}
	figures := []fields{}
	for _, f := range p.figures {
		figures = append(figures, fields{"kind": f.Kind, "about": f.About, "count": f.Count, "usual": f.Usual, "most": f.Most})
	}
	out["running"], out["figures"], out["unread"] = running, figures, p.unread
	if r.Memory != nil {
		out["memory"] = fields{"used": r.Memory.Used, "total": r.Memory.Total}
	}
	if r.Disk != nil {
		out["disk"] = fields{"used": r.Disk.Used, "total": r.Disk.Total}
	}
	return out
}

func whole(v *float64) any {
	if v == nil {
		return nil
	}
	return int(*v + 0.5)
}

// Frame says whether anything is measured at all.
func (p *Page) Frame() any { return fields{"ready": p.needs.Read != nil} }

// Read is asked by the open page and gives the readings since its last question.
func (p *Page) Read(func(string) string) any {
	p.mu.Lock()
	first := time.Since(p.asked) >= nobodyFor
	p.asked = time.Now()
	p.mu.Unlock()
	if first {
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}
	return p.System()
}

// Do has nothing to press.
func (p *Page) Do(string, json.RawMessage) any {
	return fields{"status": "refused", "text": "This is not offered here."}
}

// Summary is the same live reading for Team and the conversation footer.
func (p *Page) Summary(workers int) string {
	count := func(n int, name string) string {
		if n != 1 {
			name += "s"
		}
		return fmt.Sprintf("%d %s", n, name)
	}
	parts := []string{count(workers, "worker")}
	if p.needs.Helpers != nil {
		parts = append(parts, count(p.needs.Helpers(), "active helper")+" reported")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.readings) != 0 {
		r := p.readings[len(p.readings)-1]
		if r.Threads > 0 {
			cores := count(r.Threads, "logical core")
			if r.Load != nil {
				parts = append(parts, fmt.Sprintf("1-minute load %.2f on %s", *r.Load, cores))
			} else if r.Processor != nil {
				parts = append(parts, fmt.Sprintf("Processor %.0f%% busy on %s", *r.Processor, cores))
			}
		}
		free := func(s *Space, label string) {
			if s == nil || s.Total <= 0 || s.Used < 0 || s.Used > s.Total {
				return
			}
			n := s.Total - s.Used
			size := strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e9), ".0") + " GB"
			if n < 1e9 {
				size = fmt.Sprintf("%d MB", n/1e6)
			}
			if n > 0 && n < 1e6 {
				size = "under 1 MB"
			}
			parts = append(parts, size+" "+label)
		}
		free(r.Memory, "memory free")
		free(r.Disk, "free on the project drive")
	}
	return strings.Join(parts, " · ")
}
