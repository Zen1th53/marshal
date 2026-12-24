package project

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/project/computer"
)

// Computer is how this computer is doing now. A value counts only with its
// Known; what is not known is said to be so and never shown as 0.
type Computer struct {
	Time time.Time

	Processor string // its name; may be empty
	Threads   int
	Load      [3]float64 // over 1, 5 and 15 minutes; Threads is a full load
	LoadKnown bool
	Busy      float64 // percent
	BusyKnown bool    // not in the first reading

	MemoryTotal, MemoryFree uint64 // bytes; free is what programs can still get
	MemoryKnown             bool
	DiskTotal, DiskFree     uint64 // bytes, of the disk with the project
	DiskKnown               bool

	Celsius      float64 // the processor's temperature, on Linux
	CelsiusKnown bool
	Heat         string // on macOS, instead of degrees: "normal", "raised" or "high"; "" is unknown

	Warnings []ComputerWarning // the most urgent first
}

// ComputerWarning is a thing to tell the user. It stops and limits nothing.
type ComputerWarning struct {
	Kind    string // "hot", "disk", "memory" or "load"
	Reason  string // "Memory is running low"
	Reading string // "3.1 GB of 32 GB free"
	Advice  string // "Close programs you do not need, or use fewer workers"
}

// WatchComputer reads load, memory, disk and heat every 5 seconds, the first
// time at once, until ctx ends; then the channel is closed. A receiver that is
// slow gets the next reading later. A warning that begins is also a line in the
// journal, so it is known with no window open. One watch is enough for all.
func (p *Project) WatchComputer(ctx context.Context) <-chan Computer {
	out := make(chan Computer)
	go p.watchComputer(ctx, computer.New(p.Folder), out)
	return out
}

func (p *Project) watchComputer(ctx context.Context, w *computer.Watcher, out chan<- Computer) {
	defer close(out)
	tick := time.NewTicker(computer.Every)
	defer tick.Stop()
	for ctx.Err() == nil {
		r := w.Look(ctx)
		for _, b := range r.Begun {
			_ = p.Log(Line{Kind: "computer", Text: b.Reason + ": " + b.Reading + "."})
		}
		select {
		case out <- outward(r):
		case <-ctx.Done():
			return
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}

func outward(r computer.Reading) Computer {
	c := Computer{
		Time: r.At, Processor: r.CPU, Threads: r.Threads, Load: r.Load, LoadKnown: r.LoadKnown, Busy: r.Busy, BusyKnown: r.BusyKnown,
		MemoryTotal: r.MemoryTotal, MemoryFree: r.MemoryFree, MemoryKnown: r.MemoryKnown,
		DiskTotal: r.DiskTotal, DiskFree: r.DiskFree, DiskKnown: r.DiskKnown,
		Celsius: r.Celsius, CelsiusKnown: r.CelsiusKnown,
		Heat: map[string]string{"nominal": "normal", "moderate": "raised", "heavy": "high", "trapping": "high", "sleeping": "high"}[r.Heat],
	}
	for _, w := range r.Warnings {
		c.Warnings = append(c.Warnings, ComputerWarning(w))
	}
	return c
}
