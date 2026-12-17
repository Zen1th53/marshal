package app

import (
	"context"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestOpeningProjectKeepsSchema118AndExistingAutoRun(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	layout, err := Bootstrap(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	project, err := st.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, State: marshal.Approved, Settings: marshal.DefaultSettings()}
	if _, err := st.SetMarshalRun(ctx, project.ID, "existing", run, 0); err != nil {
		t.Fatal(err)
	}
	rt, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if got, err := rt.Store().SchemaVersion(ctx); err != nil || got != store.LatestSchemaVersion {
		t.Fatalf("schema after opening existing project = %d, %v; want %d", got, err, store.LatestSchemaVersion)
	}
	if got, err := rt.Marshal().Snapshot(ctx, "existing"); err != nil || got.State != marshal.Approved ||
		got.Settings.EffectiveWorkMode() != marshal.WorkModeAuto {
		t.Fatalf("existing Auto run = %+v, %v", got, err)
	}
}

func TestWorkModeUnlocksAfterReplacementDraftIsDelivered(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalUserCloseFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "original", "write a file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	replacement := s.Model.(marshalFakeModel).draft
	replacement.Plan.ID = "replacement"
	if _, err := s.StartPlanningFromDraft(ctx, "replacement", "write a file", replacement, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "original"); !errors.Is(err, plan.ErrPlanConflict) {
		t.Fatalf("superseded draft approval = %v", err)
	}
	if _, err := s.Approve(ctx, "replacement"); err != nil {
		t.Fatal(err)
	}
	if _, err := executeToDelivery(t, s, ctx, "replacement", func(marshal.Task, BriefContext) string { return "write a file" }, nil); err != nil {
		t.Fatal(err)
	}
	if err := deliverAsOwner(t, s, "replacement"); err != nil {
		t.Fatal(err)
	}
	if active, err := s.Store.HasActiveGoalOrRun(ctx, s.ProjectID); err != nil || active {
		t.Fatalf("superseded draft blocked work mode after delivery: %v, %v", active, err)
	}
	if id, _, err := s.Store.LatestMarshalRun(ctx, s.ProjectID); err != nil || id != "replacement" {
		t.Fatalf("recovered %q after replacement delivery: %v", id, err)
	}
}

type failingWorkModePlanner struct {
	MarshalModel
	check func() error
}

func (p failingWorkModePlanner) Draft(context.Context, string) (MarshalDraft, error) {
	return MarshalDraft{}, p.check()
}

func TestFailedPlanningReleasesWorkMode(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 1)
	planErr := errors.New("draft failed")
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto
	s.Model = failingWorkModePlanner{MarshalModel: s.Model, check: func() error {
		if _, _, err := s.Store.CommitMarshalSettings(ctx, s.ProjectID, settings, 0, "owner"); !errors.Is(err, marshal.ErrWorkModeLocked) {
			t.Errorf("work mode save during planning = %v", err)
		}
		return planErr
	}}
	if _, err := s.StartPlanning(ctx, "run", "write a file", marshal.Budget{}); !errors.Is(err, planErr) {
		t.Fatalf("planning error = %v", err)
	}
	if _, _, err := s.Store.CommitMarshalSettings(ctx, s.ProjectID, settings, 0, "owner"); err != nil {
		t.Fatalf("work mode save after model failure = %v", err)
	}
}
