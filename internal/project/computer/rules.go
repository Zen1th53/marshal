package computer

import (
	"fmt"
	"time"
)

// Warning is one thing the user should know: why, what was measured, and one
// suggestion. It never stops or limits any work by itself.
type Warning struct {
	Kind    string // one of those below
	Reason  string // a few words
	Name    string // of the device that is meant, when there can be several
	Reading string // holds no name
	Advice  string // one sentence without its full stop
}

const (
	Hot       = "hot"
	Throttled = "throttled"
	Graphics  = "graphics"
	Drive     = "drive"
	Disk      = "disk"  // the one with the project
	OtherDisk = "disks" // another one that Marshal's work fills
	Memory    = "memory"
	Load      = "load"
)

// urgency is the order in which warnings are told.
var urgency = []string{Hot, Throttled, Graphics, Drive, Disk, OtherDisk, Memory, Load}

const (
	// How often in a minute the processor slowed itself down.
	slowedFrom, slowedUntil = 100, 50
	slowedFor               = 30 * time.Second // the least time that is counted over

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
	on                   func(all []Sample, was bool, g Guard) bool
	reading              func(all []Sample) string
}

// rules for what there is one of; ofDevices has the others.
var rules = []rule{
	{Hot, "The computer is hot", "Consider fewer workers until it cools", isHot, func(all []Sample) string {
		if s := newest(all); s.CelsiusKnown {
			return "processor at " + degreesText(s.Celsius)
		}
		return "macOS slows it down against the heat"
	}},
	{Throttled, "The processor slows itself down against the heat", "Consider fewer workers until it cools", isSlowed, func(all []Sample) string {
		often, _ := slowed(all)
		return fmt.Sprintf("about %.0f times a minute", often)
	}},
	{Disk, "The disk is almost full", "Remove what you do not need before you start more work", func(all []Sample, was bool, _ Guard) bool {
		s := newest(all)
		return s.DiskKnown && short(s.DiskFree, s.DiskTotal, lowDisk, lowDiskShare, was)
	}, func(all []Sample) string {
		s := newest(all)
		return size(s.DiskFree) + " of " + size(s.DiskTotal) + " free"
	}},
	{Memory, "Memory is running low", "Close programs you do not need, or use fewer workers", func(all []Sample, was bool, _ Guard) bool {
		s := newest(all)
		return s.MemoryKnown && short(s.MemoryFree, s.MemoryTotal, lowMemory, lowMemoryShare, was)
	}, func(all []Sample) string {
		s := newest(all)
		return size(s.MemoryFree) + " of " + size(s.MemoryTotal) + " free"
	}},
	{Load, "The computer is busy", "Let running work finish before you start more", isBusy, func(all []Sample) string {
		s := newest(all)
		return fmt.Sprintf("load %.1f on %d processor threads", s.Load[0], s.Threads)
	}},
}

func newest(all []Sample) Sample { return all[len(all)-1] }

func short(free, total uint64, least, share float64, was bool) bool {
	limit := min(least, float64(total)*share)
	if was {
		limit *= enoughAgain
	}
	return float64(free) < limit
}

func isHot(all []Sample, was bool, g Guard) bool {
	if g.Off {
		return false
	}
	last := all[len(all)-1]
	switch last.Heat {
	case "heavy", "trapping", "sleeping":
		return true
	}
	var sum float64
	n := 0
	for _, s := range all {
		if s.CelsiusKnown && last.At.Sub(s.At) <= g.Over {
			sum += s.Celsius
			n++
		}
	}
	if n == 0 {
		return false
	}
	if was {
		return sum/float64(n) >= g.Until
	}
	return sum/float64(n) > g.From
}

func isSlowed(all []Sample, was bool, g Guard) bool {
	often, known := slowed(all)
	return known && !g.Off && (often > slowedFrom || was && often > slowedUntil)
}

// slowed is how often in a minute the processor slowed itself down in the last
// minute. It is not known until that was watched for a while.
func slowed(all []Sample) (often float64, known bool) {
	last := all[len(all)-1]
	first := last
	for i := len(all) - 1; i >= 0; i-- {
		s := all[i]
		// A smaller number later means that the counter began anew.
		if !s.SlowedKnown || s.Slowed > first.Slowed || last.At.Sub(s.At) > time.Minute {
			break
		}
		first = s
	}
	over := last.At.Sub(first.At)
	if over < slowedFor {
		return 0, false
	}
	return float64(last.Slowed-first.Slowed) / over.Minutes(), true
}

func isBusy(all []Sample, was bool, _ Guard) bool {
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
