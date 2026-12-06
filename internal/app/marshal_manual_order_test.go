package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func manualOrderFor(id string) ManualOrder {
	return ManualOrder{Title: "Write " + id, Instructions: "Create " + id + ".txt with one line.\nKeep other files unchanged.",
		Acceptance: []string{id + ".txt exists"}, Files: []string{id + ".txt"}, Check: "test -f " + id + ".txt"}
}

// One owner order creates the goal, an approved one-task plan and a build.
// In the governed edition a second order joins the same run only once the
// first is reviewed and merged, and review, the final check and close stay
// owner commands.
func TestManualOrderStartsBuildAndFollowUpJoinsRun(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/"+statepath.DirName+"/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", ".gitignore", "CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml")
	marshalGit(t, root, "commit", "-m", "Add fixture metadata")
	if _, err := Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	local, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx = local.Context(ctx)

	fixture, _ := marshalFixture(t, 1)
	service := r.Marshal()
	service.Model = fixture.Model
	service.GateState = fixture.GateState
	service.Reviewer = fixture.Reviewer
	service.CrossReview = fixture.CrossReview
	service.Verify, service.VerifierProvider = fixture.Verify, fixture.VerifierProvider
	service.IndependentVerify = fixture.IndependentVerify
	if service.ModelProvider == "" {
		service.ModelProvider = fixture.ModelProvider
	}
	worker := fixture.Drivers["worker"].(driver.Governed)
	worker.Check = func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
		return fixtureCheckRunner(ctx, "", "", "", dir, command)
	}
	service.Drivers = map[string]driver.Driver{"worker": manualTestWorker{worker}}
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "order"}

	// Auto mode refuses an order before it touches any state.
	if _, err := r.ManualOrder(ctx, service, envelope, "", "auto", manualOrderFor("order-1")); !errors.Is(err, marshal.ErrManualWorkModeUnavailable) {
		t.Fatalf("Auto order = %v", err)
	}
	if _, err := r.ManualGoal(ctx); !errors.Is(err, model.ErrGoalNotFound) {
		t.Fatalf("Auto order created a goal: %v", err)
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	// Without the local owner authority the order is refused.
	if _, err := r.ManualOrder(t.Context(), service, envelope, "", "stranger", manualOrderFor("order-1")); !errors.Is(err, model.ErrUnauthorized) {
		t.Fatalf("order without owner authority = %v", err)
	}
	incomplete := ManualOrder{Title: "x"}
	if marshal.ManualSafeguardsOptional {
		incomplete = ManualOrder{} // a plain-language order needs only what to do
	}
	if _, err := r.ManualOrder(ctx, service, envelope, "", "bad", incomplete); err == nil {
		t.Fatal("incomplete written order accepted")
	}
	if marshal.ManualSafeguardsOptional {
		// The default edition's orders run side by side, each in its own run:
		// TestManualOrdersRunSideBySideAndMergeDelivers covers them.
		return
	}

	stage := func(name, task string) error {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), "order")
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.ManualRunStage(ctx, service, "order", row.Revision, name, task)
		return err
	}
	requireStage := func(name, task string) {
		t.Helper()
		if err := stage(name, task); err != nil {
			t.Fatalf("%s %s: %v", name, task, err)
		}
	}
	taskState := func(id string) marshal.TaskState {
		t.Helper()
		run, err := service.Snapshot(ctx, "order")
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range run.Tasks {
			if task.PlanTaskID == id {
				return task.State
			}
		}
		t.Fatalf("task %s missing from %+v", id, run.Tasks)
		return ""
	}
	finish := func(id string) {
		t.Helper()
		if marshal.ManualSafeguardsOptional {
			requireStage("accept-unreviewed", id)
		} else {
			if err := stage("accept-unreviewed", id); err == nil || !strings.Contains(err.Error(), "review is required") {
				t.Fatalf("governed review was bypassed: %v", err)
			}
			requireStage("review", id)
		}
		requireStage("merge", id)
	}

	first, err := r.ManualOrder(ctx, service, envelope, "", "order", manualOrderFor("order-1"))
	if err != nil || first.RunID != "order" || first.TaskID != "order-1" || first.FollowUp {
		t.Fatalf("first order = %+v, %v", first, err)
	}
	goal, err := r.ManualGoal(ctx)
	if err != nil || goal.OriginalRequest != "Write order-1" {
		t.Fatalf("order goal = %+v, %v", goal, err)
	}
	if run, err := service.Snapshot(ctx, "order"); err != nil || run.State != marshal.Approved || len(run.Tasks) != 1 || run.Tasks[0].Mode != marshal.Native {
		t.Fatalf("order run = %+v, %v", run, err)
	}
	// The caller starts the build at once with the revision the order returned.
	if _, err := r.ManualRunStage(ctx, service, first.RunID, first.Revision, "build", first.TaskID); err != nil {
		t.Fatal(err)
	}
	if got := taskState("order-1"); got != marshal.HandedIn {
		t.Fatalf("order build state = %s", got)
	}
	// A hand-in still waiting for the owner blocks the next order instead of
	// being reset by the plan change.
	if _, err := r.ManualOrder(ctx, service, envelope, "order", "unused", manualOrderFor("order-2")); err == nil || !strings.Contains(err.Error(), "before the next order") {
		t.Fatalf("order over a waiting hand-in = %v", err)
	}
	finish("order-1")

	second, err := r.ManualOrder(ctx, service, envelope, "order", "unused", manualOrderFor("order-2"))
	if err != nil || second.RunID != "order" || second.TaskID != "order-2" || !second.FollowUp {
		t.Fatalf("follow-up order = %+v, %v", second, err)
	}
	if again, err := r.ManualGoal(ctx); err != nil || again.ID != goal.ID {
		t.Fatalf("follow-up order changed the goal: %+v, %v", again, err)
	}
	if got := taskState("order-1"); got != marshal.Merged {
		t.Fatalf("follow-up order reset merged work: %s", got)
	}
	if _, err := r.ManualRunStage(ctx, service, second.RunID, second.Revision, "build", second.TaskID); err != nil {
		t.Fatal(err)
	}
	finish("order-2")
	if !marshal.ManualSafeguardsOptional {
		if err := stage("close", ""); err == nil || !strings.Contains(err.Error(), "/marshal check") {
			t.Fatalf("governed order delivered before the final check: %v", err)
		}
		requireStage("check", "")
	}
	requireStage("close", "")
	if run, err := service.Snapshot(ctx, "order"); err != nil || run.State != marshal.Closed {
		t.Fatalf("closed order run = %+v, %v", run, err)
	}
}
