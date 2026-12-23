package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// changePlanVersion is what an order added during a build does to the run.
func (f slotFixture) changePlanVersion(t *testing.T) {
	t.Helper()
	run, rev := f.run(t)
	run.PlanVersion++
	if err := f.s.save(t.Context(), "run", run, rev); err != nil {
		t.Fatal(err)
	}
}

// The plan changed while a worker builds, and Marshal looks at the slots before
// the result is there. The worker keeps its slot and its result is taken.
func TestChangedPlanKeepsTheSlotOfARunningBuild(t *testing.T) {
	f := newSlotFixture(t)
	d, key := f.dispatch(t)
	f.changePlanVersion(t)
	run, rev := f.run(t)
	if _, _, err := f.s.reconcileWorkerSlots(t.Context(), "run", run, rev, false); err != nil {
		t.Fatal(err)
	}
	if slot := f.slot(t, key); slot.State != marshal.SlotRunning || f.otherLaunchFits(t) {
		t.Fatalf("the running build lost its slot: %+v", slot)
	}
	if _, err := f.s.CollectHandIn(t.Context(), "run", d); err != nil {
		t.Fatal(err)
	}
	f.expectApplied(t, key, 1)
}

// Marshal starts again between the change of the plan and the hand-in. While the
// worker lives it keeps its slot; when it has ended, the slot is free once, and
// the worker is not started a second time.
func TestRestartAfterAChangedPlanKeepsARunningBuild(t *testing.T) {
	f := newSlotFixture(t)
	_, key := f.dispatch(t)
	f.changePlanVersion(t)
	f.restart(t)
	if slot := f.slot(t, key); slot.State != marshal.SlotRunning || slot.Exit != nil || f.otherLaunchFits(t) {
		t.Fatalf("the restart took the slot of a running build: %+v", slot)
	}
	if run, _ := f.run(t); run.Tasks[0].State != marshal.Dispatched || run.Tasks[0].LaunchKey != key {
		t.Fatalf("the restart took the task from its worker: %+v", run.Tasks[0])
	}
	f.host.reboot()
	f.restart(t)
	f.restart(t)
	if slot := f.slot(t, key); slot.State != marshal.SlotReleased || !slot.Acked || *f.notified != 1 || !f.otherLaunchFits(t) {
		t.Fatalf("the slot of the ended worker: %+v, %d notices", slot, *f.notified)
	}
	if f.handIns(t) != 0 {
		t.Error("a hand-in was made up")
	}
	f.expectWorks(t, 1)
}
