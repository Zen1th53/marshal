package app

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/store"
)

type manualPlanningSpy struct {
	MarshalModel
	draft              MarshalDraft
	plans, tasks, auto int
	duringPlan         func()
}

func (m *manualPlanningSpy) Draft(context.Context, string) (MarshalDraft, error) {
	m.auto++
	return m.draft, nil
}

func (m *manualPlanningSpy) DraftManualPlan(context.Context, manualPlanningInput) (store.ManualPlanNotes, error) {
	m.plans++
	if m.duringPlan != nil {
		m.duringPlan()
	}
	return store.ManualPlanNotes{Requirements: "Keep the documented interface.", Design: "Add a short example."}, nil
}

func (m *manualPlanningSpy) DraftManualTasks(_ context.Context, input manualPlanningInput) (MarshalDraft, error) {
	m.tasks++
	if input.Notes.Requirements == "" {
		return MarshalDraft{}, errors.New("expected the saved requirements")
	}
	return m.draft, nil
}

func TestManualPlanningStagesStopAtTheirBoundaries(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	layout, err := Bootstrap(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	// Seed the persisted value directly. Both owner-facing settings writers
	// must continue to refuse switching a project to Manual.
	if _, err := r.Store().SetMarshalSettings(ctx, r.ProjectID(), marshal.DefaultSettings(), 0); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `UPDATE marshal_settings SET data_json=json_set(data_json,'$.work_mode','manual')`); err != nil {
		t.Fatal(err)
	}
	local, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx = local.Context(ctx)
	e := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-doc", IdempotencyKey: "goal"}
	goal, err := r.CommandCreateGoal(ctx, e, "Document the interface")
	if err != nil {
		t.Fatal(err)
	}
	other := CommandEnvelope{ProjectID: e.ProjectID, SessionID: "other", TargetID: "GOAL-other", IdempotencyKey: "other"}
	if _, err := r.CommandCreateGoal(ctx, other, "Add a second example"); !errors.Is(err, model.ErrGoalConflict) {
		t.Fatalf("second active goal = %v", err)
	}

	fixture, _ := marshalFixture(t, 1)
	draft := fixture.Model.(marshalFakeModel).draft
	draft.Plan.ProjectID = projectid.ID(r.ProjectIdentity())
	draft.Tasks[0].Mode = marshal.Native
	spy := &manualPlanningSpy{draft: draft, MarshalModel: fixture.Model}
	service := r.Marshal()
	service.Model = spy
	service.ApprovalActor = func(context.Context, string, string) (string, error) { return "owner", nil }
	service.RequireArchitectureAcceptance = func(context.Context) error { return errors.New("unrelated architecture is pending") }
	if _, err := service.StartPlanning(ctx, "auto", goal.DesiredOutcome, marshal.Budget{}); !errors.Is(err, ErrManualStageRequiresOwner) {
		t.Fatalf("automatic planning = %v", err)
	}
	if spy.auto != 0 || spy.plans != 0 || spy.tasks != 0 {
		t.Fatalf("goal intake started a model turn: %+v", spy)
	}

	// A model result for a superseded goal revision can never be published.
	spy.duringPlan = func() {
		edit := e
		edit.IdempotencyKey, edit.ExpectedVersion = "edit", goal.Revision
		if _, err := r.CommandEditGoal(ctx, edit, GoalEdit{DesiredOutcome: "Document the interface with examples", Reason: "clarify scope"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.ManualPlan(ctx, service, goal); !errors.Is(err, model.ErrGoalConflict) {
		t.Fatalf("stale plan result = %v", err)
	}
	spy.duringPlan = nil
	goal, err = r.ManualGoal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ManualPlan(ctx, service, goal); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Store.GetActivePlan(ctx, service.CanonicalPlanProjectID()); !errors.Is(err, plan.ErrPlanNotFound) || spy.tasks != 0 {
		t.Fatalf("planning notes created tasks: tasks=%d err=%v", spy.tasks, err)
	}

	if _, err := r.ManualTasks(ctx, service, "stale", goal, []byte(`{"goal_id":"GOAL-doc","goal_revision":1,"draft":{}}`)); !errors.Is(err, model.ErrGoalConflict) {
		t.Fatalf("stale file = %v", err)
	}
	run, err := r.ManualTasks(ctx, service, "manual", goal, nil)
	if err != nil || run.State != marshal.Drafting || len(run.Tasks) != 1 {
		t.Fatalf("manual tasks = %+v, %v", run, err)
	}
	if run.Settings.WorkMode != marshal.WorkModeManual || run.Compatibility.ProtocolVersion <= marshalRuntimeProtocol || spy.tasks != 1 {
		t.Fatalf("manual run settings=%+v compatibility=%+v task turns=%d", run.Settings, run.Compatibility, spy.tasks)
	}
	p, err := r.Store().GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil || !p.Goal.Matches(goal) {
		t.Fatalf("tasks bound to %+v instead of %s@%d: %v", p.Goal, goal.ID, goal.Revision, err)
	}
	run, err = service.Approve(ctx, "manual")
	if err != nil || run.State != marshal.Approved || run.Tasks[0].State != marshal.Queued {
		t.Fatalf("manual approval = %+v, %v", run, err)
	}
	if _, err := service.Execute(ctx, "manual", MarshalTaskBrief, nil); !errors.Is(err, ErrManualStageRequiresOwner) {
		t.Fatalf("automatic execution of Manual plan = %v", err)
	}
	run, err = service.Snapshot(ctx, "manual")
	if err != nil || run.ExecutionID != "" || run.Tasks[0].State != marshal.Queued {
		t.Fatalf("manual run advanced after approval: %+v, %v", run, err)
	}
	if active, err := r.Store().HasActiveGoalOrRun(ctx, r.ProjectID()); err != nil || !active {
		t.Fatalf("approved Manual work should keep the mode locked: %t, %v", active, err)
	}
	if _, err := r.Store().CancelGoalContract(ctx, goal.SessionID, goal.ID, goal.Revision, "end the goal"); err != nil {
		t.Fatal(err)
	}
	if active, err := r.Store().HasActiveGoalOrRun(ctx, r.ProjectID()); err != nil || active {
		t.Fatalf("cancelled Manual goal kept the mode locked: %t, %v", active, err)
	}

}

func TestManualArchitectureStatusFollowsActiveGoalRevision(t *testing.T) {
	r := browserContextRuntime(t)
	ctx := t.Context()
	if _, err := r.Store().SetMarshalSettings(ctx, r.ProjectID(), marshal.DefaultSettings(), 0); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", r.layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `UPDATE marshal_settings SET data_json=json_set(data_json,'$.work_mode','manual')`); err != nil {
		t.Fatal(err)
	}
	local, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx = local.Context(ctx)
	e := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "original", TargetID: "GOAL-doc", IdempotencyKey: "intake"}
	goal, err := r.CommandCreateGoal(ctx, e, "Document the interface")
	if err != nil {
		t.Fatal(err)
	}
	view, err := architecturereview.GenericLayouts(browserArchitectureFixture)
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(r.layout.RuntimeDir, "architecture", "review", manualArchitectureKey(manualGoalBinding(goal)))
	if _, err := architecturereview.New(architecturereview.Config{Context: ctx, Project: r.ProjectIdentity(),
		ArchitectureID: "manual-review", StateDir: directory, Proposal: browserArchitectureFixture, Layouts: view}); err != nil {
		t.Fatal(err)
	}
	if status, err := r.ArchitectureReviewStatus(ctx); err != nil || !status.Exists || status.Revision != 1 || status.Accepted {
		t.Fatalf("Manual review status = %+v, %v", status, err)
	}
	e.ExpectedVersion, e.IdempotencyKey = goal.Revision, "edit"
	if _, err := r.CommandEditGoal(ctx, e, GoalEdit{DesiredOutcome: "Document usage", Reason: "clarify scope"}); err != nil {
		t.Fatal(err)
	}
	if status, err := r.ArchitectureReviewStatus(ctx); err != nil || status.Exists {
		t.Fatalf("previous goal revision's review still shown: %+v, %v", status, err)
	}
}

func TestAutoPlanningAndApprovalStillAdvance(t *testing.T) {
	s, _ := marshalUserCloseFixture(t, 1)
	ctx := t.Context()
	spy := &manualPlanningSpy{draft: s.Model.(marshalFakeModel).draft, MarshalModel: s.Model}
	s.Model = spy
	run, err := s.StartPlanning(ctx, "auto", "write a file", marshal.Budget{})
	if err != nil || run.State != marshal.Drafting || len(run.Tasks) != 1 || spy.auto != 1 || spy.plans != 0 || spy.tasks != 0 {
		t.Fatalf("Auto draft = %+v, %v, model=%+v", run, err, spy)
	}
	if _, err := s.Approve(ctx, "auto"); err != nil {
		t.Fatal(err)
	}
	run, err = s.Execute(ctx, "auto", MarshalTaskBrief, nil)
	if err != nil || run.State != marshal.Verifying || run.Tasks[0].State != marshal.Merged {
		t.Fatalf("Auto did not advance to the delivery decision: %+v, %v", run, err)
	}
}

func TestManualBindApprovedPlanStopsBeforeBuild(t *testing.T) {
	ctx := t.Context()
	database := filepath.Join(t.TempDir(), "state.db")
	s, p := marshalBoundBudgetFixture(t, marshal.Budget{}, database)
	db, err := sql.Open("sqlite", database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `UPDATE marshal_settings SET data_json=json_set(data_json,'$.work_mode','manual')`); err != nil {
		t.Fatal(err)
	}
	run, err := s.BindApprovedPlan(ctx, "bound-manual")
	if err != nil {
		t.Fatal(err)
	}
	if run.PlanID != p.ID || run.PlanVersion != p.Version || run.State != marshal.Approved ||
		run.Settings.WorkMode != marshal.WorkModeManual || run.Tasks[0].State != marshal.Queued || run.ExecutionID != "" {
		t.Fatalf("Manual binding advanced or changed scope: %+v", run)
	}
	if _, err := s.Execute(ctx, "bound-manual", MarshalTaskBrief, nil); !errors.Is(err, ErrManualStageRequiresOwner) {
		t.Fatalf("automatic execution of bound plan = %v", err)
	}
}
