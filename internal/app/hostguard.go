package app

import (
	"fmt"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/hostwatch"
)

// The machine guard belongs to the runtime's host poller, so it works with no
// screen open. A screen only shows it.

// Rules of the published host state the guard reads. hostwatch.Policy decides
// the first two; HostRuleBusy is decided here.
const (
	hostRuleHot       = "thermal_package_temp"
	hostRuleLowMemory = "memory_available_low"
	// HostRuleBusy is active while more work waits for the processor than it
	// can run. It is reported only and changes no worker start.
	HostRuleBusy = "cpu_busy"
)

const (
	// Load counts per CPU thread, busy in percent of CPU time. Both are needed
	// to enter: a high load alone also comes from work waiting for the disk.
	hostBusyLoad        = 1.25
	hostBusyPercent     = 85
	hostBusyFor         = 30 * time.Second
	hostBusyLoadRelease = 1.0
	hostBusyPctRelease  = 75
	hostBusyReleaseFor  = time.Minute
	// hostReadingMaxAge is how long a missing CPU reading keeps the last answer.
	hostReadingMaxAge = 10 * time.Second
)

// HostWarning is one thing the owner should know about this machine: why, what
// was measured, and one suggestion. It never stops work by itself.
type HostWarning struct {
	Rule       string
	Reason     string
	Reading    string
	Suggestion string
}

// HostGuardState is what the guard knows now.
type HostGuardState struct {
	// Hot lowers the number of workers Marshal starts (HotWorkerCap).
	Hot bool
	// Warnings are the active ones, the most urgent first.
	Warnings []HostWarning
}

// HostGuardStateOf reads the guard's state from a published host reading. It
// uses levels and no edges, so a client that attaches late or from another
// process gets the state the runtime has.
func HostGuardStateOf(o control.HostObservation) HostGuardState {
	active, s := o.State.ActiveRules, o.Sample
	out := HostGuardState{Hot: active[hostRuleHot]}
	if out.Hot {
		reading := "CPU temperature cannot be read right now"
		if s.CPUPackageTempCKnown {
			reading = fmt.Sprintf("CPU at %.0f °C", s.CPUPackageTempC)
		}
		out.Warnings = append(out.Warnings, HostWarning{hostRuleHot, "The machine is hot", reading, "Consider fewer workers until it cools"})
	}
	if active[hostRuleLowMemory] {
		reading := "free memory cannot be read right now"
		if s.MemAvailableBytesKnown {
			reading = hostwatch.GBText(s.MemAvailableBytes) + " of memory free"
			if s.MemTotalBytesKnown && s.MemTotalBytes > 0 {
				reading = hostwatch.GBText(s.MemAvailableBytes) + " of " + hostwatch.GBText(s.MemTotalBytes) + " memory free"
			}
		}
		out.Warnings = append(out.Warnings, HostWarning{hostRuleLowMemory, "Memory is running low", reading, "Close programs you do not need, or use fewer workers"})
	}
	if active[HostRuleBusy] {
		reading := "CPU load cannot be read right now"
		if cpuReadable(s) {
			reading = fmt.Sprintf("load %.1f on %d CPU threads", s.CPULoadAvg1, s.CPUThreads)
		}
		out.Warnings = append(out.Warnings, HostWarning{HostRuleBusy, "The machine is busy", reading, "Let running work finish before starting more"})
	}
	return out
}

// FreshHostWarnings gives a conversation's warnings with those of the guard as
// o has them now. Notes of other kinds stay.
func FreshHostWarnings(told []control.HostWarning, o control.HostObservation) []control.HostWarning {
	out := slices.DeleteFunc(slices.Clone(told), func(w control.HostWarning) bool {
		return w.Rule == hostRuleHot || w.Rule == hostRuleLowMemory || w.Rule == HostRuleBusy
	})
	return append(out, guardWarnings(HostGuardStateOf(o))...)
}

// guardWarnings are the guard's warnings in the form a client gets.
func guardWarnings(g HostGuardState) []control.HostWarning {
	var out []control.HostWarning
	for _, w := range g.Warnings {
		out = append(out, control.HostWarning{Rule: shownRef(w.Rule), Reason: control.Text(w.Reason), Reading: w.Reading, Suggestion: control.Text(w.Suggestion)})
	}
	return out
}

// HotWorkerCap is the number of workers Marshal starts at most on a hot
// machine: half of configured, never below 2, never above configured.
func HotWorkerCap(configured int) int {
	if configured <= 0 {
		return configured
	}
	return min(configured, max(2, configured/2))
}

// HostGuard is the guard's current state. It is empty for a service that does
// not sample the host and once sampling has stopped.
func (s *PollingService) HostGuard() HostGuardState {
	if !s.PublishesHost() {
		return HostGuardState{}
	}
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	o := control.HostObservation{State: s.state}
	if all := s.ring.Samples(); len(all) > 0 {
		o.Sample = all[len(all)-1]
	}
	return HostGuardStateOf(o)
}

// HostLaneCap is the number of workers new starts may use: configured, or
// less while the machine is hot. It lives in memory only, writes no setting
// and never touches a running worker.
func (s *PollingService) HostLaneCap(configured int) int {
	if !s.PublishesHost() {
		return configured
	}
	s.hostMu.Lock()
	hot := s.state.ActiveRules[hostRuleHot]
	s.hostMu.Unlock()
	if !hot {
		return configured
	}
	return HotWorkerCap(configured)
}

// clearHostGuard lifts everything when sampling ends: a lowered worker limit
// never outlives the readings behind it.
func (s *PollingService) clearHostGuard() {
	s.hostMu.Lock()
	s.state = hostwatch.State{}
	s.hostMu.Unlock()
}

func cpuReadable(s hostwatch.Sample) bool {
	return s.CPULoadAvgKnown && s.CPUTicksKnown && s.CPUThreads > 0
}

// hostBusy decides HostRuleBusy from the samples, oldest first. Without a
// recent reading the machine is not called busy; a short gap changes nothing.
func hostBusy(samples []hostwatch.Sample, was bool) bool {
	if len(samples) == 0 {
		return false
	}
	now := samples[len(samples)-1].At
	readable := make([]hostwatch.Sample, 0, len(samples))
	for _, s := range samples {
		if cpuReadable(s) {
			readable = append(readable, s)
		}
	}
	if len(readable) == 0 || now.Sub(readable[len(readable)-1].At) > hostReadingMaxAge {
		return false
	}
	if was {
		_, high, busy, ok := cpuOver(readable, hostBusyReleaseFor)
		return !(ok && high <= hostBusyLoadRelease && busy < hostBusyPctRelease)
	}
	low, _, busy, ok := cpuOver(readable, hostBusyFor)
	return ok && low >= hostBusyLoad && busy >= hostBusyPercent
}

// cpuOver is the lowest and highest load per CPU thread and the busy percent
// over the last d. ok is false until the samples cover d without a long gap.
func cpuOver(samples []hostwatch.Sample, d time.Duration) (low, high, busy float64, ok bool) {
	last := samples[len(samples)-1]
	next := last.At
	for i := len(samples) - 1; i >= 0; i-- {
		s := samples[i]
		if next.Sub(s.At) > hostReadingMaxAge {
			return 0, 0, 0, false
		}
		next = s.At
		load := s.CPULoadAvg1 / float64(s.CPUThreads)
		if i == len(samples)-1 {
			low, high = load, load
		}
		low, high = min(low, load), max(high, load)
		if last.At.Sub(s.At) < d {
			continue
		}
		if last.CPUTicksTotal <= s.CPUTicksTotal || last.CPUTicksIdle < s.CPUTicksIdle {
			return 0, 0, 0, false
		}
		total, idle := last.CPUTicksTotal-s.CPUTicksTotal, last.CPUTicksIdle-s.CPUTicksIdle
		if idle > total {
			return 0, 0, 0, false
		}
		return low, high, 100 * float64(total-idle) / float64(total), true
	}
	return 0, 0, 0, false
}
