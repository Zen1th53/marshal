//go:build !governed

package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// D25: two Manual tasks share a file. The first is abandoned after its hand-in;
// the owner merges the second, drops the first by his order, and delivers.
// Nothing deadlocks and the run is not paused for a plan amendment.
func TestManualDroppedOrAbandonedTaskNeverBlocksAMerge(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-drop", IdempotencyKey: "GOAL-drop"}
	first, err := r.ManualOrder(ctx, service, envelope, "", "RUN-drop", ManualOrder{Instructions: "Create order-1.txt.", Files: []string{"order-1.txt", "shared.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-drop-2", ManualOrder{Instructions: "Create order-2.txt.", Files: []string{"order-2.txt", "shared.txt"}})
	if err != nil || second.RunID != first.RunID {
		t.Fatalf("second order = %+v, %v", second, err)
	}
	third, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-drop-3", ManualOrder{Instructions: "Create order-3.txt.", Files: []string{"order-3.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	runID := first.RunID
	stage := func(name, task string) (string, error) {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), runID)
		if err != nil {
			t.Fatal(err)
		}
		return r.ManualRunStage(ctx, service, runID, row.Revision, name, task)
	}
	for _, task := range []string{first.TaskID, second.TaskID} {
		if _, err := stage("build.skip-tests", task); err != nil {
			t.Fatalf("build %s: %v", task, err)
		}
	}
	// order-1 is abandoned as handed in; merging order-2 must not wait for it.
	if reply, err := stage("merge", second.TaskID); err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("merge of %s past an abandoned overlapping hand-in = %q, %v", second.TaskID, reply, err)
	}
	// A queued task is dropped by the owner's order: no escalation needed.
	if reply, err := stage("drop", third.TaskID); err != nil || !strings.Contains(reply, "is dropped") {
		t.Fatalf("drop of a queued task = %q, %v", reply, err)
	}
	reply, err := stage("drop", first.TaskID)
	if err != nil || !strings.Contains(reply, "is dropped") || !strings.Contains(reply, "/marshal close") || !strings.Contains(reply, "branch") {
		t.Fatalf("drop of the handed-in task = %q, %v", reply, err)
	}
	run, err := service.Snapshot(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Pause != nil || run.State != marshal.Verifying {
		t.Fatalf("run after the drops = %s, pause %+v", run.State, run.Pause)
	}
	if reply, err := stage("drop", second.TaskID); err == nil {
		t.Fatalf("a merged task was dropped: %q", reply)
	}
	if reply, err := stage("close", ""); err != nil || !strings.Contains(reply, "delivered") {
		t.Fatalf("close after the drop = %q, %v", reply, err)
	}
	root := r.ProjectRoot()
	if !branchHas(t, root, "HEAD", "order-2.txt") || branchHas(t, root, "HEAD", "order-1.txt") {
		t.Fatal("delivery must hold order-2 and not the dropped order-1")
	}
}

// While a worker edits overlapping files the merge still waits, and says how
// to get past it.
func TestManualMergeWaitsOnlyForALiveOverlappingBuild(t *testing.T) {
	run := marshal.Run{Settings: marshal.Settings{WorkMode: marshal.WorkModeManual}, Tasks: []marshal.Task{
		{PlanTaskID: "a", State: marshal.Dispatched, Files: []string{"x.go"}},
		{PlanTaskID: "b", State: marshal.Accepted, Files: []string{"x.go"}},
	}}
	if reason := mergeBlocked(run, 1); !strings.Contains(reason, "/marshal drop a") {
		t.Fatalf("live overlap = %q", reason)
	}
	for _, state := range []marshal.TaskState{marshal.HandedIn, marshal.Returned, marshal.Queued, marshal.Escalated, marshal.Cancelled} {
		run.Tasks[0].State = state
		if reason := mergeBlocked(run, 1); reason != "" {
			t.Fatalf("%s overlapping task blocks the merge: %q", state, reason)
		}
	}
}
