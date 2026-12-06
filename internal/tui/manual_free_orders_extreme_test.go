//go:build !governed

package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Owner's bar (default edition): an order is never refused because something
// else runs. Neither a Manual planning stage in flight nor a build holding
// the session's reservation stops it, and each order gets its own run and
// task.
func TestManualOrderAdmittedWhileStagesAndBuildsRun(t *testing.T) {
	w, _ := manualChatLease(t)
	enableManualPlanningForTest(t, w)
	manualTestModel(t, w)
	ctx := t.Context()
	// A planning stage runs in this process.
	w.manualStage.Store(&manualStageMark{stage: "architecture", since: time.Now()})
	// Another operation (a build) holds the session's reservation.
	m := w.marshalSession()
	_, holder, cancel, err := m.reserveWithHolder(context.Background(), marshal.OperationHolder{Kind: "build", Title: "Manual build"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.finishHolder(holder, cancel, false)
	order := app.ManualOrder{Instructions: "Add a short usage example to README.md.", Files: []string{"README.md"}}
	for _, want := range []string{"order-1", "order-2"} {
		reply, err := w.manualOrderCommand(ctx, order)
		if err != nil || !strings.Contains(reply, "Order task "+want) || !strings.Contains(reply, "added to a new run") {
			t.Fatalf("order while a stage and a build run = %q, %v", reply, err)
		}
	}
	// The planning stage's own refusal of a second planning stage stays.
	if _, err := w.manualPlanningCommand(ctx, "plan", "x", nil); err == nil || !strings.Contains(err.Error(), "wait for it to finish") {
		t.Fatalf("second planning stage = %v", err)
	}
}

// A build gives up the session's reservation once its worker started, so the
// next order or function does not wait; /marshal stop still reaches it.
func TestDetachedBuildStaysStoppable(t *testing.T) {
	w := &Workspace{}
	m := w.marshalSession()
	ctx, holder, cancel, err := m.reserveWithHolder(context.Background(), marshal.OperationHolder{Kind: "build", Title: "Manual build"})
	if err != nil {
		t.Fatal(err)
	}
	done := m.detachHolder(holder, cancel)
	defer done()
	if err := m.busyErrorIfBusy("order"); err != nil {
		t.Fatalf("a detached build still holds the session: %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("detaching cancelled the build")
	}
	if reply := w.marshalStop(); !strings.Contains(reply, "Stopping") {
		t.Fatalf("stop = %q", reply)
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("/marshal stop did not reach the detached build")
	}
}

// A busy receipt for an owner order or Manual function never steers the
// owner to stop the running work; other operations keep /marshal stop.
func TestManualBusyReceiptDoesNotNameStop(t *testing.T) {
	w := &Workspace{}
	m := w.marshalSession()
	_, holder, cancel, err := m.reserveWithHolder(context.Background(), marshal.OperationHolder{Kind: "review", Title: "Manual review"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.finishHolder(holder, cancel, false)
	for kind, stop := range map[string]bool{"order": false, "merge": false, "build": false, "close": true, "approve": true} {
		var refusal *marshal.RefusalError
		if err := m.busyErrorIfBusy(kind); !errors.As(err, &refusal) {
			t.Fatalf("%s: %v", kind, err)
		} else if got := slices.Contains(refusal.Receipt.NextCommands, "/marshal stop"); got != stop {
			t.Fatalf("%s receipt names /marshal stop = %t", kind, got)
		}
	}
}

// A function the owner names by task goes to the run that holds the task:
// each default-edition order is its own run.
func TestManualFunctionFindsTheTasksRun(t *testing.T) {
	manual := marshal.DefaultSettings()
	manual.WorkMode = marshal.WorkModeManual
	runs := map[string]marshal.Run{
		"RUN-1": {Settings: manual, State: marshal.Closed, Tasks: []marshal.Task{{PlanTaskID: "order-1"}}},
		"RUN-2": {Settings: manual, State: marshal.Reviewing, Tasks: []marshal.Task{{PlanTaskID: "order-2"}}},
		"RUN-3": {Settings: manual, State: marshal.Approved, Tasks: []marshal.Task{{PlanTaskID: "order-3"}}},
	}
	for task, want := range map[string]string{"order-1": "RUN-1", "order-2": "RUN-2", "order-3": "RUN-3"} {
		if got, ok := pickTaskRun(runs, "RUN-3", task); !ok || got != want {
			t.Fatalf("%s -> %s, %t; want %s", task, got, ok, want)
		}
	}
	if _, ok := pickTaskRun(runs, "RUN-3", "order-9"); ok {
		t.Fatal("an unknown task found a run")
	}
}
