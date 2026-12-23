//go:build linux

package tui

import (
	"testing"
	"time"
)

func TestWebGaugesCoverTwoMinutes(t *testing.T) {
	h, _, clock := testWatcher(t, nil)
	if got := gaugeHistory(h.snapshot()); got != nil {
		t.Fatalf("a watcher without a sample gives %v", got)
	}
	steps(h, clock, 200)
	got := gaugeHistory(h.snapshot())
	if len(got) != 24 {
		t.Fatalf("%d readings", len(got))
	}
	if first, last := got[0].At, got[len(got)-1].At; last.Sub(first) != 115*time.Second || !last.Equal(clock.now()) {
		t.Fatalf("the readings go from %s to %s, now %s", first, last, clock.now())
	}
	for i, g := range got {
		if i > 0 && g.At.Sub(got[i-1].At) != 5*time.Second {
			t.Fatalf("reading %d comes %s after the one before", i, g.At.Sub(got[i-1].At))
		}
	}
	now := consoleHostReading(h.snapshot())
	if last := got[len(got)-1]; last.CPUPct != now.CPUPct || last.MemPct != now.MemPct || last.TempC != now.TempC || last.TempC < 1 {
		t.Fatalf("the newest reading %+v is not the Board's %+v", last, now)
	}
}
