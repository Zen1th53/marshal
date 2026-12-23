//go:build linux || darwin

package app

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Keeping is remembered for exactly the entries the owner saw, also after a
// restart. It removes nothing, and a new entry is asked about alone.
func TestKeptWorkerRecordsAreNotAskedAboutAgain(t *testing.T) {
	r, owner := cleanupRuntime(t)
	root := r.layout.Root
	putTestRun(t, r, "first", marshal.Closed, "a")
	output := saveTestOutput(t, root, "first", "a", "text")
	pending := func(r *Runtime) []string {
		t.Helper()
		list, err := r.OldWorkerRecordsToDecide(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var runs []string
		for _, e := range list {
			runs = append(runs, e.RunID)
		}
		return runs
	}
	if got := pending(r); len(got) != 1 || got[0] != "first" {
		t.Fatalf("asked about %q", got)
	}
	shown := []string{listOldRecords(t, r)["first"].Revision}
	if err := r.KeepOldWorkerRecords(t.Context(), shown); !errors.Is(err, authz.ErrDenied) {
		t.Errorf("without the owner: %v", err)
	}
	if got := pending(r); len(got) != 1 {
		t.Fatal("a refused answer was kept")
	}
	if err := r.KeepOldWorkerRecords(owner, shown); err != nil {
		t.Fatal(err)
	}
	if got := pending(r); len(got) != 0 || isGone(output) {
		t.Fatalf("asked again about %q, output gone %v", got, isGone(output))
	}
	putTestRun(t, r, "second", marshal.Closed, "a")
	saveTestOutput(t, root, "second", "a", "text")
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := pending(reopened); len(got) != 1 || got[0] != "second" {
		t.Fatalf("after a restart asked about %q", got)
	}
}

// A nearly full disk asks once more about what was kept, and the answer holds
// until the disk was fine again.
func TestLowDiskAsksOnceMoreAboutKeptWorkerRecords(t *testing.T) {
	r, owner := cleanupRuntime(t)
	putTestRun(t, r, "run", marshal.Closed, "a")
	output := saveTestOutput(t, r.layout.Root, "run", "a", "text")
	shown := []string{listOldRecords(t, r)["run"].Revision}
	asked := func(want int) {
		t.Helper()
		list, err := r.OldWorkerRecordsOnLowDisk(t.Context())
		if err != nil || len(list) != want {
			t.Fatalf("asked about %+v, %v; want %d", list, err, want)
		}
	}
	if err := r.KeepOldWorkerRecords(owner, shown); err != nil {
		t.Fatal(err)
	}
	asked(1)
	if err := r.KeepOldWorkerRecordsOnLowDisk(t.Context(), shown); !errors.Is(err, authz.ErrDenied) {
		t.Errorf("without the owner: %v", err)
	}
	asked(1)
	if err := r.KeepOldWorkerRecordsOnLowDisk(owner, shown); err != nil {
		t.Fatal(err)
	}
	asked(0)
	if err := r.EndLowDiskPeriod(t.Context()); err != nil {
		t.Fatal(err)
	}
	asked(1)
	if list, err := r.OldWorkerRecordsToDecide(t.Context()); err != nil || len(list) != 0 || isGone(output) {
		t.Fatalf("without a full disk: %+v, %v, output gone %v", list, err, isGone(output))
	}
}

// A window that may not remove anything does not ask.
func TestOnlyTheLifecycleOwnerAsksAboutOldRecords(t *testing.T) {
	r, owner := cleanupRuntime(t)
	putTestRun(t, r, "run", marshal.Closed, "a")
	saveTestOutput(t, r.layout.Root, "run", "a", "text")
	lock := r.ownerLock
	r.ownerLock = nil
	list, err := r.OldWorkerRecordsToDecide(t.Context())
	keep := r.KeepOldWorkerRecords(owner, []string{"any"})
	r.ownerLock = lock
	if err != nil || len(list) != 0 || !errors.Is(keep, ErrRuntimeOwned) {
		t.Fatalf("list %+v %v, keep %v", list, err, keep)
	}
}
