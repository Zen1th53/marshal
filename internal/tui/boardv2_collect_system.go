package tui

import (
	"math"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/hostwatch"
)

// collectV2System fills b.System: the host figures the vitals row shows,
// the thermal guard, a newer release and whether MCP failed. Everything is
// in memory (the host watcher's ring, the update check's tag, the MCP
// fault); nothing is probed here.
func (w *Workspace) collectV2System(b *vm.Board) {
	s := vm.System{CPUPct: -1, MemPct: -1, DiskPct: -1, TempC: -1}
	if h := w.hostWatch.Load(); h != nil {
		snap := h.snapshot()
		if pct, ok := snap.cpuBusy(); ok {
			s.CPUPct = int(math.Round(pct))
		}
		if last, ok := snap.memorySample(); ok {
			s.MemPct = int(math.Round(float64(last.MemTotalBytes-last.MemAvailableBytes) / float64(last.MemTotalBytes) * 100))
			s.Memory = vm.Space{Used: last.MemTotalBytes - last.MemAvailableBytes, Total: last.MemTotalBytes}
		}
		c := snap.chip()
		if c.TempKnown {
			s.TempC = int(math.Round(c.Temp))
		}
		if c.DiskKnown {
			s.DiskPct, s.LowDisk = c.DiskPct, c.LowDisk
			s.Disk = c.Disk
		}
		s.ThermalGuard = c.Guard || snap.Guard.Active
		// The cap Marshal applied to itself while the machine is hot;
		// 0 until a worker start was really lowered.
		s.ThermalCap = snap.Guard.Temporary
		s.Notice = snap.Notice
	}
	w.mu.RLock()
	s.UpdateAvailable = w.state.UpdateAvailable
	w.mu.RUnlock()
	s.MCPFailure = w.webSecret(w.mcpFailure())
	s.MCPFailed = s.MCPFailure != ""
	b.System = s
}

const (
	webGaugeWindow = 2 * time.Minute
	webGaugeEvery  = 5 * time.Second
)

// webGauges fills b.System.History from the watcher's ring, and says a failure
// of Marshal's tools in the page's words.
func (w *Workspace) webGauges(b *vm.Board) {
	b.System.MCPFailure = webToolsWords(b.System.MCPFailure)
	b.System.History = nil
	if h := w.hostWatch.Load(); h != nil {
		b.System.History = gaugeHistory(h.snapshot())
	}
}

// gaugeHistory reads samples of the last webGaugeWindow, webGaugeEvery apart
// and ending with the newest, as the Board reads the newest one.
func gaugeHistory(snap hostSnapshot) []vm.Gauge {
	var out []vm.Gauge
	var newest, next time.Time
	for end := len(snap.Samples); end > 0; end-- {
		at := snap.Samples[end-1].At
		if newest.IsZero() {
			newest = at
		} else if at.After(next) {
			continue
		}
		if newest.Sub(at) > webGaugeWindow {
			break
		}
		next = at.Add(-webGaugeEvery)
		one := snap
		one.Samples = snap.Samples[:end]
		s := consoleHostReading(one)
		out = append(out, vm.Gauge{At: at.UTC(), CPUPct: s.CPUPct, MemPct: s.MemPct, TempC: s.TempC})
	}
	slices.Reverse(out)
	return out
}

// diskPeriod says whether the disk is nearly full, for the question about old
// worker records.
type diskPeriod int

const (
	diskUnknown diskPeriod = iota // not read yet
	diskLow
	diskFine
)

// diskPeriodNow is the period after was, and the size of the disk. A low-disk
// period begins with the low-disk warning and ends only when twice that space
// is free, the same mark that ends the Host view's amber: a disk that moves
// around the limit is one period. Without a reading nothing changes.
func (w *Workspace) diskPeriodNow(was diskPeriod) (now diskPeriod, total uint64) {
	h := w.hostWatch.Load()
	if h == nil {
		return was, 0
	}
	disk, ok := hostSnapshot{Samples: []hostwatch.Sample{h.observation().Sample}}.root()
	if !ok {
		return was, 0
	}
	low := h.policy.DiskFreeThresholdBytes(disk.TotalBytes)
	switch {
	case disk.FreeBytes < low:
		return diskLow, disk.TotalBytes
	case disk.FreeBytes >= 2*low:
		return diskFine, disk.TotalBytes
	}
	return was, disk.TotalBytes
}
