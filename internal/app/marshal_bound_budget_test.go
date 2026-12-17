package app

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectid"
)

func marshalBoundPlanFixture(t *testing.T, reworkLimit int, databasePath ...string) (*MarshalService, plan.ExecutionPlan) {
	t.Helper()
	ctx := t.Context()
	s, _ := marshalUserCloseFixture(t, 1, databasePath...)
	runtime := &Runtime{store: s.Store, layout: project.Layout{Root: s.Repository, Worktrees: s.Worktrees}}
	record, err := s.Store.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	goal := planGoal()
	goal.ID, goal.SessionID, goal.ProjectID = "GOAL-bound", "SESSION-bound", record.ID
	if err := s.Store.SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	request := planCreateRequest()
	request.SessionID, request.ProjectID = goal.SessionID, projectid.ID(record.ID)
	p, err := runtime.Plans().Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	p.Checks = map[string][]string{"fix": {"test -f README.md"}}
	if err := s.Store.SavePlan(ctx, p, p.Version); err != nil {
		t.Fatal(err)
	}
	p, err = runtime.Plans().Approve(ctx, projectid.ID(record.ID))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.ReworkLimit = reworkLimit
	if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	s.GovernedDrivers = map[string]driver.Driver{"test-harness": driver.Governed{Provider: "test-harness"}}
	s.InstalledVersion = func(context.Context, string) string { return "1.0" }
	if err := s.Store.SaveHarnessProfile(ctx, model.HarnessProfile{Harness: "test-harness", InstalledVersion: "1.0", ProbeEvidenceID: "bound-fixture", ProbedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return s, p
}

func TestMarshalApprovedPlanSnapshotsSettingsWithoutChangingExistingRun(t *testing.T) {
	s, p := marshalBoundPlanFixture(t, 3)
	run, err := s.BindApprovedPlan(t.Context(), "bound-settings")
	if err != nil {
		t.Fatal(err)
	}
	if run.Settings.ReworkLimit != 3 {
		t.Fatalf("bound rework limit=%d", run.Settings.ReworkLimit)
	}
	saved, err := s.Store.GetMarshalRun(t.Context(), s.ProjectID, "bound-settings")
	if err != nil || saved.Value.Settings.ReworkLimit != 3 {
		t.Fatalf("durable settings=%+v err=%v", saved.Value.Settings, err)
	}
	if run.ApprovalScopeDigest != marshalApprovalDigest(p.ApprovalScopeDigest, run) {
		t.Fatal("approval digest differs from bound run")
	}
	changed := run
	changed.Settings.Control = marshal.ControlStrict
	if marshalApprovalDigest(p.ApprovalScopeDigest, changed) == run.ApprovalScopeDigest {
		t.Fatal("changed control retains approval digest")
	}
	settings, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.ReworkLimit = 1
	if _, err := s.Store.SetMarshalSettings(t.Context(), s.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	saved, err = s.Store.GetMarshalRun(t.Context(), s.ProjectID, "bound-settings")
	if err != nil || saved.Value.Settings.ReworkLimit != 3 || saved.Revision != 1 {
		t.Fatalf("settings edit changed existing run: %+v %v", saved, err)
	}
	newRun, err := s.BindApprovedPlan(t.Context(), "new-bound-settings")
	if err != nil || newRun.Settings.ReworkLimit != settings.Value.ReworkLimit {
		t.Fatalf("new run did not bind new settings: %+v %v", newRun.Settings, err)
	}
}
