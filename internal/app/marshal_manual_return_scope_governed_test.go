//go:build governed

package app

import (
	"context"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// In the governed edition a return reason that names an existing project
// file does not widen the task or touch its plan approval, and the owner's
// task edit is refused: a contract change goes through /marshal amend.
func TestGovernedReturnNamingFileLeavesScopeAndApproval(t *testing.T) {
	ctx, r, s := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	env := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-scope", IdempotencyKey: "scope"}
	order, err := r.ManualOrder(ctx, s, env, "", "scope", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ManualRunStage(ctx, s, order.RunID, row.Revision, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	before, err := s.Snapshot(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	s.ApprovalActor = func(context.Context, string, string) (string, error) { return "owner", nil }
	if _, err := s.ReturnByUser(ctx, order.RunID, order.TaskID, "You may also edit CAPABILITIES.yaml and .gitignore."); err != nil {
		t.Fatal(err)
	}
	after, err := s.Snapshot(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Tasks[0].State != marshal.Returned {
		t.Fatalf("task not returned: %s", after.Tasks[0].State)
	}
	if !slices.Equal(after.Tasks[0].Files, before.Tasks[0].Files) {
		t.Fatalf("files widened: %v -> %v", before.Tasks[0].Files, after.Tasks[0].Files)
	}
	if after.PlanVersion != before.PlanVersion || after.ApprovalScopeDigest != before.ApprovalScopeDigest || after.Tasks[0].Instructions != before.Tasks[0].Instructions {
		t.Fatalf("plan approval changed: version %d -> %d, digest %q -> %q", before.PlanVersion, after.PlanVersion, before.ApprovalScopeDigest, after.ApprovalScopeDigest)
	}
	if _, err := r.ManualEditTask(ctx, s, order.RunID, order.TaskID, ManualTaskEdit{AddFiles: []string{"CAPABILITIES.yaml"}}); err == nil {
		t.Fatal("governed owner task edit was applied outside /marshal amend")
	}
}
