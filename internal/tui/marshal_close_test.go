package tui

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func closeTestWorkspace(t *testing.T) (*Workspace, context.Context) {
	t.Helper()
	ws, _, _ := outsideRunWorkspaceFixture(t, "close-session")
	return ws, context.Background()
}

// closeTestRun stores run under id for the acceptance workspace's Marshal.
func closeTestRun(t *testing.T, ws *Workspace, ctx context.Context, id string, state marshal.RunState) {
	t.Helper()
	bare := ws.runtime.Marshal()
	run := marshal.Run{PlanID: "PLAN-close", PlanVersion: 1, State: state, Settings: marshal.DefaultSettings(),
		Repository: ws.workDir, BaseCommit: "initial", TargetRef: "refs/heads/main"}
	if state == marshal.Verifying {
		// A run at its final check has merged its work.
		run.Tasks = []marshal.Task{{PlanTaskID: "T1", State: marshal.Merged}}
		branch := app.IntegrationBranch(id, run)
		if out, err := exec.Command("git", "-C", ws.workDir, "branch", branch).CombinedOutput(); err != nil {
			t.Fatalf("create %s: %v\n%s", branch, err, out)
		}
	}
	if _, err := bare.Store.SetMarshalRun(ctx, bare.ProjectID, id, run, 0); err != nil {
		t.Fatal(err)
	}
}

func closeTestState(t *testing.T, ws *Workspace, ctx context.Context, id string) marshal.Run {
	t.Helper()
	bare := ws.runtime.Marshal()
	record, err := bare.Store.GetMarshalRun(ctx, bare.ProjectID, id)
	if err != nil {
		t.Fatal(err)
	}
	return record.Value
}

// holdExecution stands in for a running execution: it holds the session
// like Execute does and lets go when its context ends.
func holdExecution(t *testing.T, m *marshalSession, meta marshal.OperationHolder) (context.Context, <-chan struct{}) {
	t.Helper()
	runCtx, holderID, cancel, err := m.reserveWithHolder(context.Background(), meta)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		<-runCtx.Done()
		m.finishHolder(holderID, cancel, false)
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return runCtx, done
}

// (a) A run that is already done has nothing to close, and the answer says
// so at once instead of "the panel will show the result".
func TestMarshalCloseNothingToClose(t *testing.T) {
	ws, ctx := closeTestWorkspace(t)
	if reply, err := ws.marshalClose(ctx); err != nil || reply != "Nothing to close: there is no Marshal run yet." {
		t.Fatalf("no run: %q %v", reply, err)
	}
	closeTestRun(t, ws, ctx, "RUN-done", marshal.Closed)
	reply, err := ws.marshalClose(ctx)
	if err != nil || reply != "Nothing to close: the last run is already closed." {
		t.Fatalf("closed run: %q %v", reply, err)
	}
}

// (b) A run that only waits for the owner's Accept is not "an operation
// already running": the first close says what it waits for and the key;
// the second closes without delivering, and a new goal can start.
func TestMarshalCloseWhileWaitingForAccept(t *testing.T) {
	ws, ctx := closeTestWorkspace(t)
	const id = "RUN-wait"
	closeTestRun(t, ws, ctx, id, marshal.Verifying)
	svc := ws.runtime.Marshal()
	record, err := svc.Store.GetMarshalRun(ctx, svc.ProjectID, id)
	if err != nil {
		t.Fatal(err)
	}
	record.Value.Settings.WorkMode = marshal.WorkModeManual
	if _, err := svc.Store.SetMarshalRun(ctx, svc.ProjectID, id, record.Value, record.Revision); err != nil {
		t.Fatal(err)
	}
	m := ws.marshalSession()
	if _, _, _, _, err := ws.marshalActive(ctx); err != nil {
		t.Fatal(err)
	}
	runCtx, done := holdExecution(t, m, marshal.OperationHolder{RunID: id, Kind: "verify", Title: "Verifying merged run"})
	waiting := true
	prev := runOwnerWait
	runOwnerWait = func(*app.MarshalService, string) app.OwnerWait {
		if !waiting || runCtx.Err() != nil {
			return app.OwnerWait{}
		}
		return app.OwnerWait{Kind: "architecture", Revision: 3}
	}
	t.Cleanup(func() { runOwnerWait = prev })

	reply, err := ws.marshalClose(ctx)
	want := "Waiting for you to Accept the architecture (revision 3): press a on the Board to open Architecture, then select Accept in the Web Board. To close without delivering, type /marshal close again."
	if err != nil || reply != want {
		t.Fatalf("first close:\n got %q %v\nwant %q", reply, err, want)
	}
	if strings.Contains(reply, "already running") || runCtx.Err() != nil {
		t.Fatal("the first close must only say what the run waits for")
	}
	if got := closeTestState(t, ws, ctx, id); got.State != marshal.Verifying {
		t.Fatalf("first close changed the run: %s", got.State)
	}

	reply, err = ws.marshalClose(ctx)
	if err != nil || !strings.HasPrefix(reply, "Run closed without delivering.") || !strings.Contains(reply, id+"/integration") {
		t.Fatalf("confirmed close: %q %v", reply, err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting execution was not stopped")
	}
	got := closeTestState(t, ws, ctx, id)
	if got.State != marshal.Closed || got.DeliveryKind != app.DeliveryNotDelivered || got.Pause != nil {
		t.Fatalf("run after close: %s %q %+v", got.State, got.DeliveryKind, got.Pause)
	}
	if m.currentBlocker() != nil {
		t.Fatal("the session is still held after the close")
	}
	if reply, err := ws.marshalClose(ctx); err != nil || reply != "Nothing to close: the last run is already closed." {
		t.Fatalf("close after close: %q %v", reply, err)
	}
	// A new goal starts with a fresh reservation of the session.
	_, cancel, err := m.reserve()
	if err != nil {
		t.Fatalf("a new goal cannot start after the close: %v", err)
	}
	m.finish(cancel)
	if recoveredRunContinues(got) {
		t.Fatal("a closed run must not continue by itself")
	}
}

// The confirmation is for the same run and does not survive another answer.
func TestMarshalCloseConfirmationIsPerRun(t *testing.T) {
	m := &marshalSession{}
	now := time.Now()
	if m.armClose("RUN-1", now) {
		t.Fatal("the first close must not confirm")
	}
	if m.armClose("RUN-2", now) {
		t.Fatal("a close of another run must not confirm")
	}
	if !m.armClose("RUN-2", now.Add(time.Minute)) {
		t.Fatal("the second close of the same run confirms")
	}
	if m.armClose("RUN-2", now.Add(2*time.Minute)) {
		t.Fatal("a confirmation is used once")
	}
	if m.armClose("RUN-2", now.Add(3*time.Minute+closeConfirmWindow)) {
		t.Fatal("an old first close must not confirm")
	}
}

// (c) While a worker really builds, close says so and offers stop-then-close;
// nothing is stopped or changed.
func TestMarshalCloseWhileBuilding(t *testing.T) {
	ws, ctx := closeTestWorkspace(t)
	const id = "RUN-build"
	closeTestRun(t, ws, ctx, id, marshal.Dispatching)
	if _, _, _, _, err := ws.marshalActive(ctx); err != nil {
		t.Fatal(err)
	}
	m := ws.marshalSession()
	runCtx, _ := holdExecution(t, m, marshal.OperationHolder{RunID: id, Kind: "dispatch", TaskID: "modulo", Title: "Running task modulo"})
	for range 2 {
		reply, err := ws.marshalClose(ctx)
		want := "A worker is building task modulo. To close the run now: /stop, then /marshal close; it closes without delivering."
		if err != nil || reply != want {
			t.Fatalf("close while building:\n got %q %v\nwant %q", reply, err, want)
		}
	}
	if runCtx.Err() != nil {
		t.Fatal("close stopped the building worker")
	}
	if got := closeTestState(t, ws, ctx, id); got.State != marshal.Dispatching {
		t.Fatalf("close changed the building run: %s", got.State)
	}
}

// After /marshal stop, nothing drives the run: close closes it without
// delivering and names the branch that keeps the work.
func TestMarshalCloseStoppedRun(t *testing.T) {
	ws, ctx := closeTestWorkspace(t)
	const id = "RUN-stopped"
	closeTestRun(t, ws, ctx, id, marshal.Merging)
	reply, err := ws.marshalClose(ctx)
	if err != nil || !strings.HasPrefix(reply, "Run closed without delivering.") || !strings.Contains(reply, "main was not changed") {
		t.Fatalf("close stopped run: %q %v", reply, err)
	}
	if got := closeTestState(t, ws, ctx, id); got.State != marshal.Closed || got.DeliveryKind != app.DeliveryNotDelivered {
		t.Fatalf("run after close: %s %q", got.State, got.DeliveryKind)
	}
}

// A run still being planned has no work to close.
func TestMarshalCloseDraftingRun(t *testing.T) {
	ws, ctx := closeTestWorkspace(t)
	closeTestRun(t, ws, ctx, "RUN-draft", marshal.Drafting)
	// The Marshal chat binds the run it plans.
	service, provider, _, err := ws.marshalService(ctx, "RUN-draft")
	if err != nil {
		t.Fatal(err)
	}
	m := ws.marshalSession()
	m.mu.Lock()
	m.service, m.runID, m.provider = service, "RUN-draft", provider
	m.mu.Unlock()
	reply, err := ws.marshalClose(ctx)
	// Auto approves its own plan, so the answer does not send the owner to
	// a plan approval that is not theirs.
	want := "Nothing to close yet: no work has started for this goal."
	if ownerPlanGate {
		want = "Nothing to close yet: no work has started. When the plan is ready, approve it with y on the Board."
	}
	if err != nil || reply != want {
		t.Fatalf("close drafting run: %q %v, want %q", reply, err, want)
	}
}
