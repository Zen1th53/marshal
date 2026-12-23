package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// Marshal was killed while its worker went on. The next start does not give the
// task to a second worker, and tells the owner that it cannot say whether the
// first one ended.
func TestWorkerThatOutlivesMarshalKeepsItsTask(t *testing.T) {
	f := newLaunchFixture(t)
	ctx := t.Context()
	if _, err := f.s.Dispatch(ctx, "run", "a", "write"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := f.s.Store.StartManualAttempt(ctx, f.s.ProjectID, marshal.ManualAttempt{RequestID: "killed", RunID: "run", TaskID: "a",
		Stage: "build", Phase: "build", Started: now, Deadline: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	before, err := f.s.Snapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}

	f.s.LaunchSupervisor = &driver.LaunchSupervisor{Journal: f.journal, Processes: f.host}
	if got, err := f.s.LaunchSupervisor.Inspect(before.Tasks[0].LaunchKey); err != nil || got == driver.LaunchExited || got == driver.LaunchAbsent {
		t.Fatalf("the worker is not running: %v, %v", got, err)
	}
	if err := f.s.recoverManualAttempts(ctx); err != nil {
		t.Fatal(err)
	}
	run, err := f.s.Snapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if task := run.Tasks[0]; task.State != marshal.Dispatched || task.LaunchKey != before.Tasks[0].LaunchKey || task.Branch != before.Tasks[0].Branch {
		t.Errorf("the task was taken from its worker: %s on %s", task.State, task.Branch)
	}
	if !f.host.procs[0].alive {
		t.Error("the worker was stopped")
	}
	attempts, err := f.s.Store.ManualAttempts(ctx, f.s.ProjectID, "run")
	if err != nil {
		t.Fatal(err)
	}
	cut := vm.CutOffBuild(run.Tasks[0], attempts, "")
	if cut == nil || !strings.Contains(cut.Label(), "Marshal cannot tell whether its worker ended") {
		t.Errorf("the owner reads %+v", cut)
	}
}
