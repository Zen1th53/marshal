package computer

import (
	"fmt"
	"time"
)

// Warning is one thing the user should know: why, what was measured, and one
// suggestion. It never stops or limits any work by itself.
type Warning struct {
	Kind    string // Hot, Memory, Disk or Load
	Reason  string // a few words
	Reading string
	Advice  string // one sentence without its full stop
}

const (
	Hot    = "hot"
	Memory = "memory"
	Disk   = "disk"
	Load   = "load"
)

const (
	hotFrom, hotUntil = 90, 85 // degrees, on the average of hotFor
	hotFor            = 30 * time.Second

	lowMemory      = 8 << 30 // bytes, or a tenth of the memory when that is less
	lowMemoryShare = 0.10
	lowDisk        = 10e9 // bytes, or a twentieth of the disk when that is less
	lowDiskShare   = 0.05
	// Something that was short stays so until there is this much more of it, or
	// the warning would come and go.
	enoughAgain = 1.2

	// Load for each processor thread, and busy in percent. Both are needed: a
	// high load alone also comes from work that waits for the disk.
	loadFrom, busyFrom, busyFor   = 1.25, 85, 30 * time.Second
	loadUntil, busyUntil, calmFor = 1.0, 75, time.Minute
	longestGap                    = 2*Every + time.Second // between two samples that are taken together
)

// rule decides from the samples, oldest first, whether a warning holds now.
type rule struct {
	kind, reason, advice string
	on                   func(all []Sample, was bool) bool
	reading              func(Sample) string
}

// rules in the order of their urgency.
var rules = []rule{
	{Hot, "The computer is hot", "Consider fewer workers until it cools", isHot, func(s Sample) string {
		if s.CelsiusKnown {
			return fmt.Sprintf("processor at %.0f °C", s.Celsius)
		}
		return "macOS slows it down against the heat"
	}},
	{Disk, "The disk is almost full", "Remove what you do not need before you start more work", func(all []Sample, was bool) bool {
		s := all[len(all)-1]
		return s.DiskKnown && short(s.DiskFree, s.DiskTotal, lowDisk, lowDiskShare, was)
	}, func(s Sample) string { return size(s.DiskFree) + " of " + size(s.DiskTotal) + " free" }},
	{Memory, "Memory is running low", "Close programs you do not need, or use fewer workers", func(all []Sample, was bool) bool {
		s := all[len(all)-1]
		return s.MemoryKnown && short(s.MemoryFree, s.MemoryTotal, lowMemory, lowMemoryShare, was)
	}, func(s Sample) string { return size(s.MemoryFree) + " of " + size(s.MemoryTotal) + " free" }},
	{Load, "The computer is busy", "Let running work finish before you start more", isBusy, func(s Sample) string {
		return fmt.Sprintf("load %.1f on %d processor threads", s.Load[0], s.Threads)
	}},
}

func short(free, total uint64, least, share float64, was bool) bool {
	limit := min(least, float64(total)*share)
	if was {
		limit *= enoughAgain
	}
	return float64(free) < limit
}

func isHot(all []Sample, was bool) bool {
	last := all[len(all)-1]
	switch last.Heat {
	case "heavy", "trapping", "sleeping":
		return true
	}
	var sum float64
	n := 0
	for _, s := range all {
		if s.CelsiusKnown && last.At.Sub(s.At) <= hotFor {
			sum += s.Celsius
			n++
		}
	}
	if n == 0 {
		return false
	}
	if was {
		return sum/float64(n) >= hotUntil
	}
	return sum/float64(n) > hotFrom
}

func isBusy(all []Sample, was bool) bool {
	if was {
		_, high, busy, ok := over(all, calmFor)
		return !ok && all[len(all)-1].LoadKnown || ok && (high > loadUntil || busy >= busyUntil)
	}
	low, _, busy, ok := over(all, busyFor)
	return ok && low >= loadFrom && busy >= busyFrom
}

// over is the lowest and the highest load for each thread and the busy percent
// of the last d. ok is false until the samples cover it without a long gap.
func over(all []Sample, d time.Duration) (low, high, busy float64, ok bool) {
	last := all[len(all)-1]
	next := last.At
	for i := len(all) - 1; i >= 0; i-- {
		s := all[i]
		if !s.LoadKnown || s.Threads < 1 || next.Sub(s.At) > longestGap {
			return 0, 0, 0, false
		}
		next = s.At
		load := s.Load[0] / float64(s.Threads)
		if i == len(all)-1 {
			low, high = load, load
		}
		low, high = min(low, load), max(high, load)
		if last.At.Sub(s.At) >= d {
			busy, ok = busyBetween(s, last)
			return low, high, busy, ok
		}
	}
	return 0, 0, 0, false
}

func size(bytes uint64) string {
	if gb := float64(bytes) / 1e9; gb < 10 {
		return fmt.Sprintf("%.1f GB", gb)
	}
	return fmt.Sprintf("%d GB", bytes/1e9)
}
