//go:build linux

package tui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestQueryAuthoritySavedFixtureParity(t *testing.T) {
	w, r := realControlWorkspace(t, "session-queries")
	a := w.controlSource().Authority.(*runtimeControlAuthority)
	ctx := t.Context()
	var fixture struct{ Goal model.GoalContract }
	raw, err := os.ReadFile("../app/testdata/control_queries.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	fixture.Goal.ProjectID = r.ProjectIdentity()
	if err = r.Store().SaveGoalContract(ctx, fixture.Goal, 0); err != nil {
		t.Fatal(err)
	}
	runs, err := execution.NewFileRunStore(filepath.Join(r.ProjectRoot(), statepath.DirName, "execution", "runs"))
	if err != nil {
		t.Fatal(err)
	}
	run := execution.ExecutionRun{RunID: "run-query-authority", ProjectID: a.projectID, SessionID: w.sessionID, GoalID: fixture.Goal.ID, GoalRevision: 1, State: execution.RunRunning, Tasks: map[string]execution.TaskExecution{"task-a": {TaskID: "task-a", Dependencies: []string{"task-b"}}}, Checkpoints: []execution.CheckpointRecord{{CheckpointID: "checkpoint-queries", RunID: "run-query-authority"}}}
	if err = runs.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	foreign := run
	foreign.RunID = "run-foreign"
	foreign.SessionID = "another-session"
	if err = runs.CreateRun(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	equal := func(label string, old, new any, oe, ne error) {
		t.Helper()
		if !reflect.DeepEqual(old, new) || (oe == nil) != (ne == nil) || oe != nil && oe.Error() != ne.Error() {
			t.Fatalf("%s parity: old %#v (%v), new %#v (%v)", label, old, oe, new, ne)
		}
	}
	oldGoal, oe := r.Store().GetActiveGoalContract(ctx, w.sessionID)
	newGoal, ne := a.CurrentGoal(ctx)
	equal("goal", oldGoal, newGoal, oe, ne)
	oldRun, oe := r.Execution().GetRun(ctx, run.RunID)
	newRun, ne := a.GetRun(ctx, run.RunID)
	equal("execution", oldRun, newRun, oe, ne)
	oldRuns, oe := r.Execution().ListRuns(ctx)
	newRuns, ne := a.Runs(ctx)
	// The canonical run store enumerates a map; compare values independent
	// of the iteration order of these two read-only snapshots.
	byID := func(a, b execution.ExecutionRun) int { return strings.Compare(a.RunID, b.RunID) }
	slices.SortFunc(oldRuns, byID)
	slices.SortFunc(newRuns, byID)
	equal("runs", oldRuns, newRuns, oe, ne)
	oldTasks, oe := r.Tasks(ctx)
	newTasks, ne := a.Tasks(ctx)
	equal("tasks", oldTasks, newTasks, oe, ne)
	oldAgents, oe := r.Agents(ctx)
	newAgents, ne := a.Agents(ctx)
	equal("agents", oldAgents, newAgents, oe, ne)
	oldTokens, oe := r.TokenMetadata(ctx)
	newTokens, ne := a.TokenMetadata(ctx)
	equal("token metadata", oldTokens, newTokens, oe, ne)
	oldPreference, oe := r.CodexModelPreference(ctx)
	newPreference, ne := a.CodexModelPreference(ctx)
	equal("model preference", oldPreference, newPreference, oe, ne)
	oldPlan, oe := r.Plans().Current(ctx, a.projectID)
	newPlan, ne := a.ExecutionPlan(ctx)
	equal("execution plan", oldPlan, newPlan, oe, ne)
	checkpoints, err := a.Checkpoints(ctx)
	if err != nil || !reflect.DeepEqual(checkpoints, run.Checkpoints) {
		t.Fatalf("session checkpoints: %#v %v", checkpoints, err)
	}
	current, err := a.CurrentRunID(ctx)
	if err != nil || current != run.RunID {
		t.Fatalf("session run: %q %v", current, err)
	}
	// Compare the old queue projection from the durable goal. A foreign run
	// must not contribute approvals or checkpoints to this session.
	pending, err := a.PendingApprovals(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending queue: %#v %v", pending, err)
	}
	resolved, err := a.ResolvedApprovals(ctx)
	if err != nil || !reflect.DeepEqual(resolved, []*execution.RuntimeApproval{goalApprovalRecord(oldGoal)}) {
		t.Fatalf("resolved queue: %#v %v", resolved, err)
	}
	var detached *runtimeControlAuthority
	if _, err = detached.CodexHealth(ctx); !errors.Is(err, errNoRuntime) {
		t.Fatalf("no-runtime error identity: %v", err)
	}
	// Reads return independent nested values.
	newRun.Tasks["task-a"] = execution.TaskExecution{TaskID: "changed"}
	again, err := a.GetRun(ctx, run.RunID)
	if err != nil || again.Tasks["task-a"].TaskID != "task-a" {
		t.Fatalf("aliased execution snapshot: %#v %v", again, err)
	}
}
