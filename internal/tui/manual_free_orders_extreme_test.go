//go:build !governed

package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Owner's bar (default edition): an order is never refused because something
// else runs. Neither a Manual planning stage in flight nor a build holding
// the session's reservation stops it, and follow-up orders join the run.
func TestManualOrderAdmittedWhileStagesAndBuildsRun(t *testing.T) {
	w, _ := manualChatLease(t)
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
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
	for i, want := range []string{"order-1", "order-2"} {
		where := []string{"added to a new run", "added to the current run"}[i]
		reply, err := w.manualOrderCommand(ctx, order)
		if err != nil || !strings.Contains(reply, "Order task "+want) || !strings.Contains(reply, where) || strings.Contains(reply, "did not start") {
			t.Fatalf("order while a stage and a build run = %q, %v", reply, err)
		}
	}
	// The planning stage's own refusal of a second planning stage stays.
	if _, err := w.manualPlanningCommand(ctx, "plan", "x", nil); err == nil || !strings.Contains(err.Error(), "wait for it to finish") {
		t.Fatalf("second planning stage = %v", err)
	}
}

// A default-edition Manual function holds no session reservation, so the
// next order or function does not wait for it; /marshal stop still reaches it.
func TestDetachedManualFunctionStaysStoppable(t *testing.T) {
	w := &Workspace{}
	m := w.marshalSession()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := m.trackDetached(cancel, false)
	defer done()
	if err := m.busyErrorIfBusy("order"); err != nil {
		t.Fatalf("a running Manual function holds the session: %v", err)
	}
	if reply := w.marshalStop(); !strings.Contains(reply, "Stopping") {
		t.Fatalf("stop = %q", reply)
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("/marshal stop did not reach the running Manual function")
	}
}

// A Manual function on the Marshal's own model (a review, a planning stage)
// still counts as a Marshal step: a Marshal switch waits for it and is
// applied when it finishes. A build or merge does not hold the Marshal.
func TestManualMarshalTurnDefersMarshalSwitch(t *testing.T) {
	w := &Workspace{}
	m := w.marshalSession()
	drained := make(chan struct{}, 1)
	m.onIdle = func() { drained <- struct{}{} }
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	build := m.trackDetached(cancel, false)
	if w.marshalBusy() {
		t.Fatal("a build holds the Marshal")
	}
	review := m.trackDetached(cancel, true)
	if !w.marshalBusy() {
		t.Fatal("a review on the Marshal's model does not hold the Marshal")
	}
	m.mu.Lock()
	m.nextProvider = "claude"
	m.mu.Unlock()
	build()
	select {
	case <-drained:
		t.Fatal("the queued switch drained while the review still runs")
	default:
	}
	review()
	if w.marshalBusy() {
		t.Fatal("the Marshal stays held after the review")
	}
	select {
	case <-drained:
	default:
		t.Fatal("the queued Marshal switch did not drain when the review finished")
	}
}

// A function the owner names by task goes to the run that holds the task:
// older editions recorded orders in separate runs.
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
