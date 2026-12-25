package project

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/project/computer"
)

func TestComputerOutward(t *testing.T) {
	c := outward(computer.Reading{Sample: computer.Sample{Heat: "heavy", Threads: 4}, Warnings: []computer.Warning{{Kind: computer.Hot, Reason: "a", Reading: "b", Advice: "c"}}})
	if c.Heat != "high" || c.Threads != 4 || len(c.Warnings) != 1 || c.Warnings[0] != (ComputerWarning{"hot", "a", "b", "c"}) || outward(computer.Reading{}).Heat != "" {
		t.Errorf("%+v", c)
	}
}

// The name of a device is for the windows and not for a report.
func TestNameOfADevice(t *testing.T) {
	w := computer.Warning{Kind: computer.OtherDisk, Reason: "a", Name: "/work", Reading: "b", Advice: "c"}
	if c := outward(computer.Reading{Warnings: []computer.Warning{w}}); c.Warnings[0] != (ComputerWarning{"disks", "a", "/work: b", "c"}) {
		t.Errorf("%+v", c.Warnings)
	}
}

func TestHeatGuard(t *testing.T) {
	newOldPlace(t) // no choice of a real earlier Marshal
	h, dir := New(), t.TempDir()
	h.KeepIn(dir)
	if g, err := h.HeatGuard(); err != nil || g != UsualHeatGuard {
		t.Errorf("%+v, %v", g, err)
	}
	if err := h.SaveHeatGuard(HeatGuard{From: 80, Until: 90}); err == nil {
		t.Error("the warning would never go")
	}
	if err := h.SaveHeatGuard(HeatGuard{Off: true, From: 80}); err != nil {
		t.Fatal(err)
	}
	again := New()
	again.KeepIn(dir)
	if g, err := again.HeatGuard(); err != nil || g != (HeatGuard{Off: true, From: 80, Until: 75, Over: 30 * time.Second}) {
		t.Errorf("%+v, %v", g, err)
	}
}

// The watch ends with its context, also while nobody receives. What only
// another program knows is not asked for.
func TestWatchComputerEnds(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	ctx, stop := context.WithCancel(t.Context())
	out := make(chan Computer)
	go p.watchComputer(ctx, &computer.Watcher{}, out)
	if c := <-out; !c.MemoryKnown || !c.DiskKnown || len(c.Disks) == 0 || c.Time.IsZero() {
		t.Errorf("%+v", c)
	}
	stop()
	select {
	case _, more := <-out:
		if more {
			t.Error("another reading after the end")
		}
	case <-time.After(5 * time.Second):
		t.Error("it did not end")
	}
}
