//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/usage"
)

var vitalsNow = time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)

// vitalsHost is the fixture host snapshot: two tick samples (10000/8500 then
// 11000/9270 → 23% busy), package 61 °C, 48 GiB of 100 used, and a root mount
// 71% full. lowDisk forces the low-disk flag.
func vitalsHost(lowDisk bool) *hostSnapshot {
	free, used := uint64(290e9), uint64(710e9)
	if lowDisk {
		free, used = uint64(9e9), uint64(991e9)
	}
	a := hostwatch.Sample{At: vitalsNow.Add(-time.Second), CPUTicksTotal: 10000, CPUTicksIdle: 8500, CPUTicksKnown: true}
	b := hostwatch.Sample{
		At:                     vitalsNow,
		CPUTicksTotal:          11000,
		CPUTicksIdle:           9270,
		CPUTicksKnown:          true,
		CPUPackageTempC:        61,
		CPUPackageTempCKnown:   true,
		MemTotalBytes:          100 << 20,
		MemTotalBytesKnown:     true,
		MemAvailableBytes:      52 << 20,
		MemAvailableBytesKnown: true,
		DiskMounts:             []hostwatch.DiskMountUsage{{MountPoint: "/", TotalBytes: 1000e9, UsedBytes: used, FreeBytes: free, Known: true}},
	}
	snap := &hostSnapshot{Now: vitalsNow, Samples: []hostwatch.Sample{a, b}, Policy: hostwatch.DefaultPolicy(), Active: map[string]bool{}}
	return snap
}

// vitalsFixture is the TestVitalsLineWidths fixture visual.
func vitalsFixture(th *Theme) boardVisual {
	qs := []usage.Quota{
		{Provider: "claude", Known: true, Windows: []usage.Window{{Label: "wk", LeftPercent: 58, ResetsAt: vitalsNow.Add(98 * time.Hour)}}, AsOf: vitalsNow.Add(-5 * time.Minute)},
		{Provider: "codex", Known: true, Windows: []usage.Window{{Label: "5h", LeftPercent: 88, ResetsAt: vitalsNow.Add(3*time.Hour + 30*time.Minute)}}, AsOf: vitalsNow.Add(-time.Minute)},
		{Provider: "agy", Reason: usage.NotExposed},
		{Provider: "opencode", Reason: usage.NotExposed},
	}
	return boardVisual{
		theme: th,
		now:   vitalsNow,
		board: model.Board{Lanes: []model.Lane{
			{State: model.LaneWorking}, {State: model.LaneWorking}, {State: model.LaneWorking},
		}},
		health: map[string]string{"claude": "ready", "codex": "ready", "agy": "re-verify"},
		host:   vitalsHost(false),
		vitals: vitalsData{quotas: qs, read: true, installed: map[string]bool{"claude": true, "codex": true, "agy": true, "opencode": true}},
	}
}

func TestVitalsLineWidths(t *testing.T) {
	v := vitalsFixture(NewTheme(ThemeNoColor, true, false))
	for _, width := range []int{160, 120, 100, 80, 56} {
		line, _ := v.vitalsLine(width)
		got := StripANSI(line)
		if !strings.Contains(got, "58% left") || !strings.Contains(got, "cpu 23%") || !strings.Contains(got, "3 building · 0 reviewing") {
			t.Errorf("w=%d: missing the lead limit, CPU or work counts: %q", width, got)
		}
		if width > 56 && !strings.Contains(got, "88% left") {
			t.Errorf("w=%d: missing the second known limit: %q", width, got)
		}
		if n := VisibleLen(line); n != width {
			t.Errorf("w=%d: visible width %d", width, n)
		}
	}
	for w := 40; w <= 200; w++ {
		line, _ := v.vitalsLine(w)
		plain := StripANSI(line)
		if strings.Contains(plain, "◆ —") || strings.Contains(plain, "● —") {
			t.Fatalf("w=%d: unreadable limits lost their reasons: %q", w, plain)
		}
		if strings.Contains(plain, "◆ ") != strings.Contains(plain, "● ") {
			t.Fatalf("w=%d: unreadable limits did not give way together: %q", w, plain)
		}
	}
}

func TestVitalsHonesty(t *testing.T) {
	th := NewTheme(ThemeNoColor, true, false)
	// No host watcher: the right block is only the running count.
	noHost := vitalsFixture(th)
	noHost.host = nil
	line, _ := noHost.vitalsLine(160)
	if got := strings.TrimRight(StripANSI(line), " "); !strings.HasSuffix(got, "3 building · 0 reviewing") || strings.Contains(got, "cpu") {
		t.Fatalf("no host watcher: %q", got)
	}
	// One host sample: cpu is unknown.
	oneSample := vitalsFixture(th)
	snap := *oneSample.host
	snap.Samples = snap.Samples[1:]
	oneSample.host = &snap
	if line, _ := oneSample.vitalsLine(160); !strings.Contains(StripANSI(line), "cpu n/a") {
		t.Fatalf("one sample: %q", StripANSI(line))
	}
	// No reading yet: the provider parts say so. Since v0.9.0 a reading
	// already known shows before this session's first read (the read flag
	// no longer hides it), so only a provider with no reading says checking.
	notRead := vitalsFixture(th)
	notRead.vitals.read = false
	notRead.vitals.quotas = nil
	if line, _ := notRead.vitalsLine(160); !strings.Contains(StripANSI(line), "✳ claude checking…") {
		t.Fatalf("not read: %q", StripANSI(line))
	}
	cached := vitalsFixture(th)
	cached.vitals.read = false
	if line, _ := cached.vitalsLine(160); !strings.Contains(StripANSI(line), "58% left") {
		t.Fatalf("a known reading is hidden before the first read: %q", StripANSI(line))
	}
	// A quota whose last report is too old gives its reason.
	staleClaude := vitalsFixture(th)
	staleClaude.vitals.quotas[0] = usage.Quota{Provider: "claude", Reason: usage.ReasonStale}
	if line, _ := staleClaude.vitalsLine(210); !strings.Contains(StripANSI(line), "✳ limits out of date") {
		t.Fatalf("reason stale: %q", StripANSI(line))
	}
	// A stale-but-shown Known quota is marked old.
	staleShown := vitalsFixture(th)
	staleShown.vitals.quotas[0] = usage.Quota{Provider: "claude", Known: true, Stale: true, AsOf: vitalsNow.Add(-3 * time.Hour), Windows: []usage.Window{{Label: "wk", LeftPercent: 58, ResetsAt: vitalsNow.Add(98 * time.Hour)}}}
	if line, _ := staleShown.vitalsLine(210); !strings.Contains(StripANSI(line), "✳ claude ▓▓░ weekly ~58% left ·4d · Stale · updated 3h00m ago") {
		t.Fatalf("stale shown: %q", StripANSI(line))
	}
	// A reading becomes stale at the freshness boundary without a new poll.
	justFresh := vitalsFixture(th)
	justFresh.vitals.quotas[0] = usage.Quota{Provider: "claude", Known: true, AsOf: vitalsNow.Add(-30 * time.Minute), Windows: []usage.Window{{Label: "wk", LeftPercent: 58, ResetsAt: vitalsNow.Add(98 * time.Hour)}}}
	if line, _ := justFresh.vitalsLine(210); !strings.Contains(StripANSI(line), "Stale · updated 30m ago") {
		t.Fatalf("a 30-minute reading did not become stale: %q", StripANSI(line))
	}
	// A low disk survives the drop step even at the narrow width.
	low := vitalsFixture(th)
	low.host = vitalsHost(true)
	if line, _ := low.vitalsLine(56); !strings.Contains(StripANSI(line), "disk") {
		t.Fatalf("low disk dropped at w=56: %q", StripANSI(line))
	}
}

func TestVitalsASCII(t *testing.T) {
	v := vitalsFixture(NewTheme(ThemeNoColor, false, false))
	line := v.render(layout.Pane{ID: layout.Vitals, Rect: layout.Rect{W: 80, H: 1}})[0]
	got := StripANSI(line)
	if VisibleLen(line) != 80 || !strings.Contains(got, "cl weekly 58% left") || !strings.Contains(got, "cx 5h 88% left") {
		t.Errorf("ascii vitals lost a known limit or changed width: %q", got)
	}
	for _, r := range got {
		if r > 127 {
			t.Fatalf("non-ASCII character %q in %q", r, got)
		}
	}
}

func TestVitalsOnNonBoardScreens(t *testing.T) {
	// The diff viewer.
	wd, _ := boardWorkspace(t)
	wd.diffViewer = NewDiffViewer(nil, "")
	wd.diffViewer.OpenRaw("task changes", "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-old\n+new\n")
	lines, cursor, _ := wd.frameLinesFull(120, 40)
	if len(lines) != 40 || !strings.Contains(StripANSI(lines[0]), "building") {
		t.Fatalf("diff viewer row 0 is not the vitals row: %q (%d lines)", StripANSI(lines[0]), len(lines))
	}
	if cursor < 1 {
		t.Fatalf("diff viewer cursor %d did not move for the vitals row", cursor)
	}
	// The classic screen.
	wc, _ := boardWorkspace(t)
	wc.setBoardView(true)
	lines, cursor, _ = wc.frameLinesFull(120, 40)
	if len(lines) != 40 || !strings.Contains(StripANSI(lines[0]), "building") {
		t.Fatalf("classic row 0 is not the vitals row: %q", StripANSI(lines[0]))
	}
	if cursor < 1 {
		t.Fatalf("classic cursor %d did not move for the vitals row", cursor)
	}
}

func TestVitalsHits(t *testing.T) {
	var hits []boardHit
	v := vitalsFixture(NewTheme(ThemeNoColor, true, false))
	v.hits = &hits
	v.providers = true // so a provider span records its hit
	v.renderLines(layout.Pane{ID: layout.Vitals, Rect: layout.Rect{X: 0, Y: 0, W: 160, H: 1}})
	want := map[string]bool{"health": false, "host": false, "lanes": false}
	for _, h := range hits {
		if h.kind != hitChip || h.row != 0 {
			t.Fatalf("unexpected hit %+v", h)
		}
		if _, ok := want[h.id]; ok {
			want[h.id] = true
		}
	}
	for id, seen := range want {
		if !seen {
			t.Errorf("no hitChip %q on the vitals row", id)
		}
	}
}

// TestVitalsLowDiskRule: the vitals row's amber disk follows the agreed rule,
// free space below min(10 GB, 5% of the disk), exactly as the doctor and the
// Host view do; no margin above it.
func TestVitalsLowDiskRule(t *testing.T) {
	for _, tc := range []struct {
		total, free uint64
		low         bool
	}{
		{1000e9, 9.9e9, true}, // 5% is 50 GB: 10 GB binds
		{1000e9, 10e9, false}, // at the threshold is not below it
		{1000e9, 15e9, false}, // under 2x the threshold: not low
		{100e9, 4.9e9, true},  // 5% is 5 GB: it binds
		{100e9, 6e9, false},
	} {
		snap := vitalsHost(false)
		last := &snap.Samples[len(snap.Samples)-1]
		last.DiskMounts = []hostwatch.DiskMountUsage{{MountPoint: "/", TotalBytes: tc.total, UsedBytes: tc.total - tc.free, FreeBytes: tc.free, Known: true}}
		if got := snap.chip().LowDisk; got != tc.low {
			t.Errorf("total %v free %v: low %v, want %v", tc.total, tc.free, got, tc.low)
		}
	}
}
