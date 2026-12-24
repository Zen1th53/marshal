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

	// Every disk of this computer once, the project's among them, without those on
	// other computers.
	Disks []ComputerDisk
	// Graphics cards and drives that tell something. macOS tells no temperature of
	// either; a card that sleeps is left out.
	Cards  []GraphicsCard
	Drives []DriveHeat

	// OwnMemory is held by Marshal with all programs below it, such as engines and
	// checks; OwnPrograms counts them. What they share is counted for each.
	OwnMemory   uint64 // bytes
	OwnPrograms int
	OwnKnown    bool

	Warnings []ComputerWarning // the most urgent first
}

// ComputerDisk is a disk, or several volumes that share their free space.
type ComputerDisk struct {
	Place       string // "/", "/Volumes/Films"
	Total, Free uint64 // bytes
	Project     bool   // the project's folder is on it
	System      bool   // the system is on it
	GoCache     bool   // Go keeps its builds on it
}

// GraphicsCard is a graphics card. A value counts only with its Known.
type GraphicsCard struct {
	Name         string
	Celsius      float64
	CelsiusKnown bool
	Busy         float64 // percent
	BusyKnown    bool
	Used, Total  uint64 // bytes of its own memory
	MemoryKnown  bool
}

// DriveHeat is the temperature of a drive.
type DriveHeat struct {
	Name    string // its model; may be empty
	Celsius float64
}

// ComputerWarning is a thing to tell the user. It stops and limits nothing.
type ComputerWarning struct {
	// Kind is "hot", "throttled", "disk" (the project's), "memory" or "load"; or
	// "graphics", "drive" or "disks" (the system's or that of Go's builds), of which
	// there can be several: Reading names the device.
	Kind    string
	Reason  string // "Memory is running low"
	Reading string // "3.1 GB of 32 GB free"
	Advice  string // "Close programs you do not need, or use fewer workers"
}

// WatchComputer reads load, memory, disk and heat every 5 seconds, the first
// time at once, until ctx ends; then the channel is closed. A receiver that is
// slow gets the next reading later. A warning that begins is also a line in the
// journal, so it is known with no window open. One watch is enough for all.
func (p *Project) WatchComputer(ctx context.Context) <-chan Computer {
	return p.WatchComputerWith(ctx, nil)
}

// WatchComputerWith is WatchComputer with what the user chose about the warnings
// of heat. chosen is asked at every reading, so that a change counts at once; nil
// is as usual.
func (p *Project) WatchComputerWith(ctx context.Context, chosen func() HeatGuard) <-chan Computer {
	w := computer.New(p.Folder)
	if chosen != nil {
		w.Guard = func() computer.Guard { return computer.Guard(chosen()) }
	}
	out := make(chan Computer)
	go p.watchComputer(ctx, w, out)
	return out
}

func (p *Project) watchComputer(ctx context.Context, w *computer.Watcher, out chan<- Computer) {
	defer close(out)
	var most uint64
	defer func() {
		if most > 0 {
			_ = p.KeepMemory("Marshal", most)
		}
	}()
	tick := time.NewTicker(computer.Every)
	defer tick.Stop()
	for ctx.Err() == nil {
		r := w.Look(ctx)
		if r.OwnKnown {
			most = max(most, r.Own.Bytes)
		}
		for _, b := range r.Begun {
			line := Line{Kind: "computer", Text: b.Reason + ": " + b.Reading + "."}
			if b.Name != "" { // it stays out of reports
				line.Here = b.Reason + ": " + shown(b) + "."
			}
			_ = p.Log(line)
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
		c.Warnings = append(c.Warnings, ComputerWarning{Kind: w.Kind, Reason: w.Reason, Reading: shown(w), Advice: w.Advice})
	}
	for _, d := range r.Disks {
		c.Disks = append(c.Disks, ComputerDisk(d))
	}
	for _, g := range r.Cards {
		c.Cards = append(c.Cards, GraphicsCard(g))
	}
	for _, d := range r.Drives {
		c.Drives = append(c.Drives, DriveHeat{Name: d.Name, Celsius: d.Celsius})
	}
	c.OwnMemory, c.OwnPrograms, c.OwnKnown = r.Own.Bytes, r.Own.Programs, r.OwnKnown
	return c
}

// shown is the reading with the name of the device.
func shown(w computer.Warning) string {
	if w.Name == "" {
		return w.Reading
	}
	return w.Name + ": " + w.Reading
}
