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

// The watch ends with its context, also while nobody receives. The heat is not
// asked for, because that starts another program.
func TestWatchComputerEnds(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	ctx, stop := context.WithCancel(t.Context())
	w := computer.New(p.Folder)
	w.WithoutHeat()
	out := make(chan Computer)
	go p.watchComputer(ctx, w, out)
	if c := <-out; !c.MemoryKnown || !c.DiskKnown || c.Time.IsZero() {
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
