//go:build linux

package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// runControlAllWorkspace is a workspace on a real runtime whose session has
// the given runs, with per-run control applied straight to the engine (the
// state change /pause run:<id> records, without resume restarting
// execution) and failing for the runs in fail.
func runControlAllWorkspace(t *testing.T, runs []execution.ExecutionRun, fail ...string) (*Workspace, context.Context) {
	t.Helper()
	_, w, ctx := acceptanceWorkspace(t)
	store, err := execution.NewFileRunStore(filepath.Join(w.workDir, statepath.DirName, "execution", "runs"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, run := range runs {
		run.ProjectID, run.SessionID, run.StartedAt, run.UpdatedAt = projectid.ID(w.runtime.ProjectIdentity()), w.sessionID, now, now
		if err := store.CreateRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	installRunControlSeam(t, w, fail...)
	return w, ctx
}

// installRunControlSeam applies per-run control straight to the engine (the
// state change /pause run:<id> records, without resume restarting
// execution), failing for the runs in fail, and gives the workspace a
// Marshal run whose dispatch the pause holds.
func installRunControlSeam(t *testing.T, w *Workspace, fail ...string) {
	t.Helper()
	old := runControlEach
	t.Cleanup(func() { runControlEach = old })
	runControlEach = func(ctx context.Context, r *app.Runtime, e app.CommandEnvelope, operation string) (execution.RunControlResult, error) {
		id := strings.TrimPrefix(e.TargetID, "run:")
		for _, f := range fail {
			if f == id {
				return execution.RunControlResult{}, fmt.Errorf("%w: run %s moved", execution.ErrRunConflict, id)
			}
		}
		return r.Execution().Engine().ControlRun(ctx, id, operation, e.ExpectedVersion)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-marshal"
	m.mu.Unlock()
}

func runStates(t *testing.T, w *Workspace, ctx context.Context) map[string]execution.RunState {
	t.Helper()
	_, runs, err := w.cmd.sessionRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]execution.RunState{}
	for _, run := range runs {
		out[run.RunID] = run.State
	}
	return out
}

func TestStopAndContinueLeaveOtherPausesAlone(t *testing.T) {
	w, ctx := runControlAllWorkspace(t, []execution.ExecutionRun{
		{RunID: "running", State: execution.RunRunning},
		{RunID: "approval", State: execution.RunNeedsApproval},
		{RunID: "paused", State: execution.RunPaused},
	})
	if _, err := w.ExecuteCommand(ctx, "/pause all"); err != nil {
		t.Fatal(err)
	}
	if got := runStates(t, w, ctx); got["running"] != execution.RunPaused ||
		got["approval"] != execution.RunNeedsApproval || got["paused"] != execution.RunPaused {
		t.Fatalf("Stop changed unrelated waits: %v", got)
	}
	if _, err := w.ExecuteCommand(ctx, "continue"); err != nil {
		t.Fatal(err)
	}
	if got := runStates(t, w, ctx); got["running"] != execution.RunRunning ||
		got["approval"] != execution.RunNeedsApproval || got["paused"] != execution.RunPaused {
		t.Fatalf("Continue changed unrelated waits: %v", got)
	}
}

func TestStopReturnsFailureAndKeepsOtherWorkStopped(t *testing.T) {
	w, ctx := runControlAllWorkspace(t, []execution.ExecutionRun{
		{RunID: "stoppable", State: execution.RunRunning},
		{RunID: "failed", State: execution.RunRunning},
	}, "failed")
	if _, err := w.ExecuteCommand(ctx, "/stop all"); !strings.Contains(fmt.Sprint(err), "moved") {
		t.Fatalf("Stop failure: %v", err)
	}
	if got := runStates(t, w, ctx); got["stoppable"] != execution.RunPaused || got["failed"] != execution.RunRunning {
		t.Fatalf("after partial Stop: %v", got)
	}
	if _, err := w.ExecuteCommand(ctx, "/marshal resume"); err != nil {
		t.Fatal(err)
	}
	if got := runStates(t, w, ctx)["stoppable"]; got != execution.RunRunning {
		t.Fatalf("after Continue: %s", got)
	}
}

// A retry, a move or a card's action after Stop takes the stop back for the
// run it resumes: its execution is ready again and its hold ends. Other runs'
// stops and pauses stay.
func TestDecisionAfterStopResumesTheStoppedRun(t *testing.T) {
	w, ctx := runControlAllWorkspace(t, []execution.ExecutionRun{
		{RunID: "root", State: execution.RunRunning, PlanID: "PLAN-1", PlanVersion: 2},
		{RunID: "other", State: execution.RunRunning, PlanID: "PLAN-2", PlanVersion: 1},
		{RunID: "paused", State: execution.RunPaused, PlanID: "PLAN-1", PlanVersion: 2},
	})
	service := w.runtime.Marshal()
	run := marshal.Run{State: marshal.Dispatching, PlanID: "PLAN-1", PlanVersion: 2, Process05Bound: true, Settings: marshal.DefaultSettings()}
	if _, err := service.Store.SetMarshalRun(ctx, service.ProjectID, "RUN-marshal", run, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecuteCommand(ctx, "/stop"); err != nil {
		t.Fatal(err)
	}
	w.marshalSession().holdDispatch("RUN-marshal")
	w.cmd.stoppedMarshal, w.cmd.stoppedDispatch = "RUN-marshal", "RUN-marshal"
	if got := runStates(t, w, ctx); got["root"] != execution.RunPaused || got["other"] != execution.RunPaused {
		t.Fatalf("Stop: %v", got)
	}
	if err := w.cmd.resumeStoppedParts(ctx, "RUN-marshal"); err != nil {
		t.Fatal(err)
	}
	if got := runStates(t, w, ctx); got["root"] != execution.RunRunning || got["other"] != execution.RunPaused || got["paused"] != execution.RunPaused {
		t.Fatalf("after the decision: %v", got)
	}
	if w.marshalSession().pausedFor("RUN-marshal") {
		t.Fatal("the stop still holds new work")
	}
	// A later Continue must not look for that stop, on this run or another.
	w.cmd.forgetStop("RUN-another")
	if w.cmd.stoppedMarshal != "RUN-marshal" {
		t.Fatal("another run's decision forgot this stop")
	}
	w.cmd.forgetStop("RUN-marshal")
	if w.cmd.stoppedMarshal != "" || w.cmd.stoppedDispatch != "" {
		t.Fatalf("the answered stop is remembered: %q %q", w.cmd.stoppedMarshal, w.cmd.stoppedDispatch)
	}
}

// A part of the run that saves between the reading and the Stop is asked again.
func TestStopAsksAgainAfterAConflict(t *testing.T) {
	w, ctx := runControlAllWorkspace(t, []execution.ExecutionRun{{RunID: "running", State: execution.RunRunning}})
	control, asked := runControlEach, 0
	runControlEach = func(ctx context.Context, r *app.Runtime, e app.CommandEnvelope, operation string) (execution.RunControlResult, error) {
		if asked++; asked == 1 {
			return execution.RunControlResult{}, fmt.Errorf("%w: it was saved meanwhile", execution.ErrRunConflict)
		}
		return control(ctx, r, e, operation)
	}
	if _, err := w.ExecuteCommand(ctx, "/pause all"); err != nil {
		t.Fatal(err)
	}
	if got := runStates(t, w, ctx); got["running"] != execution.RunPaused || asked != 2 {
		t.Fatalf("after %d attempts: %v", asked, got)
	}
}
