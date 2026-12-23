package app

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/store"
)

// lockAutoNow locks Auto for the rest of a test whose fixture ran in Auto.
func lockAutoNow(t *testing.T) { t.Cleanup(marshal.SetAutoOpenForTests(false)) }

func TestSavedAutoProjectOpensInManual(t *testing.T) {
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
	project, err := st.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode, settings.ManualBuildMinutes = marshal.WorkModeAuto, 47
	if _, err := st.SetMarshalSettings(ctx, project.ID, settings, 0); err != nil {
		t.Fatal(err)
	}
	finished := marshal.Run{PlanID: "earlier", PlanVersion: 1, State: marshal.Closed, Settings: settings, Tasks: []marshal.Task{{PlanTaskID: "T1", State: marshal.Accepted}}}
	if _, err := st.SetMarshalRun(ctx, project.ID, "earlier", finished, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	lockAutoNow(t)

	rt, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := rt.Store().GetMarshalSettings(ctx, rt.ProjectID())
	if err != nil || got.Value.WorkMode != marshal.WorkModeManual || got.Value.ManualBuildMinutes != 47 {
		t.Fatalf("settings after opening: %+v, %v", got, err)
	}
	if run, err := rt.Marshal().Snapshot(ctx, "earlier"); err != nil || run.State != marshal.Closed || len(run.Tasks) != 1 ||
		run.Settings.EffectiveWorkMode() != marshal.WorkModeAuto {
		t.Fatalf("the earlier run changed: %+v, %v", run, err)
	}
	if note := rt.TakeAutoLockNotice(ctx, "board"); note != autoLockedProjectText {
		t.Fatalf("notice %q", note)
	}
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	rt, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if note := rt.TakeAutoLockNotice(ctx, "board"); note != "" {
		t.Fatalf("the notice came again: %q", note)
	}
}

func TestNewProjectIsStillAskedAndHasNoAutoNotice(t *testing.T) {
	lockAutoNow(t)
	ctx, root := t.Context(), runtimeRepo(t).Path()
	if _, err := Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	rt, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if asks, err := rt.Store().ProjectNeedsWorkModeChoice(ctx, rt.ProjectID()); err != nil || !asks {
		t.Fatalf("a new project does not ask: %v, %v", asks, err)
	}
	if note := rt.TakeAutoLockNotice(ctx, "board"); note != "" {
		t.Fatalf("a new project was told %q", note)
	}
}

// A project without an active goal or run takes a new order in Manual.
func requireFreeForManual(t *testing.T, s *MarshalService) {
	t.Helper()
	if active, err := s.Store.HasActiveGoalOrRun(t.Context(), s.ProjectID); err != nil || active {
		t.Fatalf("the Auto run still holds the project: %v, %v", active, err)
	}
	if got, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID); err != nil || got.Value.WorkMode != marshal.WorkModeManual {
		t.Fatalf("the project is in %q, %v", got.Value.WorkMode, err)
	}
}

func branches(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return string(out)
}

func TestLockSetsAsideAnAutoDraft(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalUserCloseFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "auto-run", "write a file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	lockAutoNow(t)
	if _, err := s.Approve(ctx, "auto-run"); !errors.Is(err, marshal.ErrAutoLocked) {
		t.Fatalf("approving an Auto plan was answered with %v", err)
	}
	if err := s.lockAutoProject(ctx); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Store.GetActivePlan(ctx, s.CanonicalPlanProjectID()); err != nil || p.State != plan.StateCancelled || len(p.Tasks) == 0 {
		t.Fatalf("the set-aside plan is %+v, %v", p, err)
	}
	if _, text, err := s.Store.AutoLockNotice(ctx, s.ProjectID); err != nil || !strings.HasPrefix(text, autoLockedProjectText) || !strings.Contains(text, "set aside") {
		t.Fatalf("notice %q, %v", text, err)
	}
	requireFreeForManual(t, s)
	id, _, err := s.Store.AutoLockNotice(ctx, s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.lockAutoProject(ctx); err != nil {
		t.Fatal(err)
	}
	if again, _, _ := s.Store.AutoLockNotice(ctx, s.ProjectID); again != id {
		t.Fatal("a second opening has a second notice")
	}
}

func TestLockStopsAnApprovedAutoRun(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalUserCloseFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "auto-run", "write a file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "auto-run"); err != nil {
		t.Fatal(err)
	}
	lockAutoNow(t)
	if _, err := s.Execute(ctx, "auto-run", func(marshal.Task, BriefContext) string { return "" }, nil); !errors.Is(err, marshal.ErrAutoLocked) {
		t.Fatalf("executing an Auto run was answered with %v", err)
	}
	if err := s.lockAutoProject(ctx); err != nil {
		t.Fatal(err)
	}
	run, _, err := s.load(ctx, "auto-run")
	if err != nil || run.State != marshal.Closed || run.DeliveryKind != DeliveryNotDelivered || len(run.Tasks) == 0 {
		t.Fatalf("the stopped run is %+v, %v", run, err)
	}
	requireFreeForManual(t, s)
}

// A run with finished work that was not delivered: its branch stays and is
// named, the target branch does not move.
func TestLockKeepsTheWorkOfAnUndeliveredAutoRun(t *testing.T) {
	ctx := t.Context()
	s, repo := marshalUserCloseFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "auto-run", "write a file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "auto-run"); err != nil {
		t.Fatal(err)
	}
	before, err := executeToDelivery(t, s, ctx, "auto-run", func(marshal.Task, BriefContext) string { return "write a file" }, nil)
	if err != nil {
		t.Fatal(err)
	}
	integration := IntegrationBranch("auto-run", before)
	refs := branches(t, repo)
	lockAutoNow(t)
	if err := s.lockAutoProject(ctx); err != nil {
		t.Fatal(err)
	}
	run, _, err := s.load(ctx, "auto-run")
	if err != nil || run.State != marshal.Closed || run.DeliveryKind != DeliveryNotDelivered || len(run.Tasks) != len(before.Tasks) {
		t.Fatalf("the stopped run is %+v, %v", run, err)
	}
	if after := branches(t, repo); after != refs {
		t.Fatalf("branches changed:\n%s\n---\n%s", refs, after)
	}
	_, text, err := s.Store.AutoLockNotice(ctx, s.ProjectID)
	if err != nil || !strings.Contains(text, "nothing was delivered") || !strings.Contains(text, integration) {
		t.Fatalf("notice %q does not name %q, %v", text, integration, err)
	}
	if err := s.lockAutoProject(ctx); err != nil {
		t.Fatal(err)
	}
	if _, again, _ := s.Store.AutoLockNotice(ctx, s.ProjectID); again != text {
		t.Fatalf("a second opening said %q", again)
	}
}

func TestAutoRunCannotContinueWhileLocked(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalUserCloseFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "auto-run", "write a file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "auto-run"); err != nil {
		t.Fatal(err)
	}
	lockAutoNow(t)
	if err := s.autoRunLocked(ctx, "auto-run"); !errors.Is(err, marshal.ErrAutoLocked) {
		t.Fatalf("the run may continue: %v", err)
	}
	if _, err := s.Resume(ctx, "auto-run"); !errors.Is(err, marshal.ErrAutoLocked) {
		t.Fatalf("resume was answered with %v", err)
	}
	if err := s.autoRunLocked(ctx, "no-such-run"); err != nil {
		t.Fatalf("a run that is not stored: %v", err)
	}
}
