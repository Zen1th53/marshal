package measure

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

type clock struct{ at time.Time }

func (c *clock) now() time.Time                    { return c.at }
func (c *clock) pass(d time.Duration)              { c.at = c.at.Add(d) }
func awake() time.Duration                         { return 0 }
func unread(processgroup.Reference) (uint64, bool) { return 0, false }

func timed(c *clock) *Worker { return newWorker(c.now, awake, unread, time.Hour, time.Hour) }

func TestWorkerSilence(t *testing.T) {
	c := &clock{time.Now()}
	w := timed(c)
	c.pass(time.Hour) // Marshal prepares the launch.
	w.Started(processgroup.Reference{})
	c.pass(3 * time.Second)
	w.Output()
	c.pass(40 * time.Second)
	w.Output()
	w.Exited()
	c.pass(5 * time.Minute) // Marshal's own work between two processes.
	w.Output()
	w.Started(processgroup.Reference{})
	c.pass(time.Second)
	w.Output()
	if _, ok := w.Result(); ok {
		t.Fatal("a running attempt has a result")
	}
	c.pass(7 * time.Second)
	w.Exited()
	c.pass(time.Minute)
	w.End()
	c.pass(time.Hour)
	w.Output()
	w.End()
	r, ok := w.Result()
	if !ok || !r.Printed || r.Longest != 40*time.Second || r.Trailing != 7*time.Second {
		t.Fatalf("result %+v, %v", r, ok)
	}
	if r.Looks != 0 || r.PeakBytes != 0 {
		t.Fatalf("memory that was never read must stay unknown: %+v", r)
	}
}

func TestWorkerThatPrintedNothing(t *testing.T) {
	c := &clock{time.Now()}
	w := timed(c)
	w.Started(processgroup.Reference{})
	c.pass(time.Minute)
	w.End()
	if r, ok := w.Result(); !ok || r.Printed || r.Longest != 0 || r.Trailing != time.Minute {
		t.Fatalf("result %+v, %v", r, ok)
	}
}

func TestNoProcessNoResult(t *testing.T) {
	w := timed(&clock{time.Now()})
	w.Output()
	w.End()
	if r, ok := w.Result(); ok {
		t.Fatalf("an attempt without a process was measured: %+v", r)
	}
}

func TestWorkerPeakMemory(t *testing.T) {
	readings := []uint64{100, 700, 300}
	w := newWorker(time.Now, awake, func(processgroup.Reference) (uint64, bool) {
		if len(readings) == 0 {
			return 0, false // The processes are gone: not a reading of zero.
		}
		next := readings[0]
		readings = readings[1:]
		return next, true
	}, time.Hour, time.Hour)
	w.roots = []processgroup.Reference{{PID: 1 << 30, Start: "synthetic"}}
	for range 5 {
		root := w.roots
		w.look()
		w.roots = root
	}
	w.started = true
	w.End()
	if r, _ := w.Result(); r.PeakBytes != 700 || r.Looks != 3 {
		t.Fatalf("result %+v", r)
	}
}

// The readings of a real worker that starts a tool of its own.
func TestMemoryOfARealProcessTree(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no memory readings on this system")
	}
	cmd := exec.Command("/bin/sh", "-c", "sleep 60 & wait")
	release, err := processgroup.WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = processgroup.Stop(cmd); _ = cmd.Wait() }()
	ref, err := processgroup.Identify(cmd)
	if err != nil {
		t.Fatal(err)
	}
	w := newWorker(time.Now, awake, treeMemory, time.Millisecond, 10*time.Millisecond)
	w.Started(ref)
	deadline := time.Now().Add(20 * time.Second)
	for {
		w.mu.Lock()
		peak, looks := w.peak, w.looks
		w.mu.Unlock()
		if looks > 0 {
			if peak < 64<<10 || peak > 1<<30 {
				t.Fatalf("%d bytes for a shell and a sleep", peak)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the worker's memory was never read")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if bytes, ok := treeMemory(processgroup.Reference{PID: ref.PID, Start: "another process"}); ok {
		t.Fatalf("a process that reused the number was read: %d", bytes)
	}
	w.End()
}

func TestMemoryRecords(t *testing.T) {
	wanted := map[int]bool{10: true, 11: true, 12: true}
	if got, ok := psResident("   10   2048\n   11    512\n   99   4096\n", wanted); !ok || got != 2560<<10 {
		t.Fatalf("ps: %d, %v", got, ok)
	}
	for _, out := range []string{"", "ps: illegal option\n", "10\n", "10 x\n", "99 5\n", "10 0\n"} {
		if got, ok := psResident(out, wanted); ok {
			t.Errorf("ps %q read as %d", out, got)
		}
	}
	if got, ok := statmResident("5000 321 100 1 0 400 0\n"); !ok || got != 321 {
		t.Fatalf("statm: %d, %v", got, ok)
	}
	for _, statm := range []string{"", "5000", "5000 x", strings.Repeat("0 ", 7)} {
		if got, ok := statmResident(statm); ok {
			t.Errorf("statm %q read as %d", statm, got)
		}
	}
}
