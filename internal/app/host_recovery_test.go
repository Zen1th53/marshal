package app

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

func TestHostRecoveryKeepsOriginalSessionWithoutWorkspace(t *testing.T) {
	r := runtimeForPlan(t)
	goal, err := r.store.GetActiveGoalContract(t.Context(), "SESSION-plan")
	if err != nil {
		t.Fatal(err)
	}
	goal.ProjectID = r.ProjectIdentity()
	goal.RequestDigest = model.SessionRecoveryDigest(goal.OriginalRequest)
	goal.Revision++
	if err = r.store.SaveGoalContract(t.Context(), goal, goal.Revision-1); err != nil {
		t.Fatal(err)
	}
	host, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	if err = host.StartRecovery("SESSION-plan"); err != nil {
		t.Fatal(err)
	}
	original := host.recovery
	if err = host.StartRecovery("replacement-client"); err != nil {
		t.Fatal(err)
	}
	if host.recovery != original || host.recovery.sessionID != "SESSION-plan" {
		t.Fatal("replacement client changed recovery identity")
	}
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx := local.Context(t.Context())
	binding, _, _, err := r.recoveryHooks.Observe(ctx, model.SessionRecovery{})
	if err != nil {
		t.Fatal(err)
	}
	goal, err = r.store.GetActiveGoalContract(ctx, "SESSION-plan")
	if err != nil {
		t.Fatal(err)
	}
	if binding.GoalID != goal.ID || binding.GoalRevision != goal.Revision || binding.ProjectID != r.ProjectIdentity() {
		t.Fatalf("host recovery lost canonical session: %+v", binding)
	}
	service := r.WorkspaceRecovery(r.recoveryHooks)
	rec, err := service.Checkpoint(ctx, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "SESSION-plan", TargetID: "host-recovery", IdempotencyKey: "host-checkpoint"}, binding, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if rec.SourceSessionID != "SESSION-plan" || rec.Binding != binding {
		t.Fatalf("checkpoint changed binding: %+v", rec)
	}
}
