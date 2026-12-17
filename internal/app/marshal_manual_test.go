package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

type manualPlanningSpy struct {
	MarshalModel
	draft              MarshalDraft
	plans, tasks, auto int
	duringPlan         func()
	direct             bool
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
	if input.Notes.Requirements == "" && !m.direct {
		return MarshalDraft{}, errors.New("expected the saved requirements")
	}
	return m.draft, nil
}

// manualTestWorker shares the in-process fixture runner and hand-in assembly.
type manualTestWorker struct{ driver.Governed }

func (manualTestWorker) Mode() marshal.WorkerMode { return marshal.Native }

func (w manualTestWorker) Wait(ctx context.Context, h *driver.Handle) (marshal.HandIn, error) {
	handIn, err := w.Governed.Wait(ctx, h)
	handIn.Mode = marshal.Native
	return handIn, err
}

func TestManualPlanningStagesStopAtTheirBoundaries(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/"+statepath.DirName+"/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", ".gitignore", "CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml")
	marshalGit(t, root, "commit", "-m", "Add fixture metadata")
	_, err := Bootstrap(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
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
	strongFixtureProviders(t, r, service, "worker")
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

	if _, _, err := r.ManualTasks(ctx, service, "stale", goal, "", []byte(`{"goal_id":"GOAL-doc","goal_revision":1,"draft":{}}`)); !errors.Is(err, model.ErrGoalConflict) {
		t.Fatalf("stale file = %v", err)
	}
	_, run, err := r.ManualTasks(ctx, service, "manual", goal, "", nil)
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
	if !marshal.ManualSafeguardsOptional {
		service.RequireArchitectureAcceptance = nil
	}
	service.GateState = fixture.GateState
	service.Reviewer = fixture.Reviewer
	service.CrossReview = fixture.CrossReview
	service.Verify, service.VerifierProvider = fixture.Verify, fixture.VerifierProvider
	if service.ModelProvider == "" {
		service.ModelProvider = fixture.ModelProvider
	}
	service.IndependentVerify = fixture.IndependentVerify
	worker := fixture.Drivers["worker"].(driver.Governed)
	worker.Check = func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
		return fixtureCheckRunner(ctx, "", "", "", dir, command)
	}
	service.Drivers = map[string]driver.Driver{run.Tasks[0].Worker: manualTestWorker{worker}}
	stage := func(name, task string) error {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), "manual")
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.ManualRunStage(ctx, service, "manual", row.Revision, name, task)
		return err
	}
	requireStage := func(name, task string) {
		t.Helper()
		if err := stage(name, task); err != nil {
			t.Fatalf("%s %s: %v", name, task, err)
		}
	}
	assertState := func(taskState marshal.TaskState, runState marshal.RunState) {
		t.Helper()
		current, err := service.Snapshot(ctx, "manual")
		if err != nil || current.Tasks[0].State != taskState || current.State != runState {
			t.Fatalf("expected %s/%s, got %+v: %v", taskState, runState, current, err)
		}
	}

	if marshal.ManualSafeguardsOptional {
		requireStage("build.skip-tests", "a")
		handIn, err := r.Store().GetMarshalHandIn(ctx, "manual", "a", 1)
		if err != nil || len(handIn.Value.CheckResults) != 0 {
			t.Fatalf("skipped checks ran: %+v, %v", handIn.Value.CheckResults, err)
		}
		assertState(marshal.HandedIn, marshal.Reviewing)
		// Run on the owner's chat order, the record says the Marshal chat
		// did it rather than naming the owner alone.
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), "manual")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.ManualRunStage(WithMarshalChatOrder(ctx), service, "manual", row.Revision, "accept-unreviewed", "a"); err != nil {
			t.Fatal(err)
		}
		history, err := r.Store().MarshalDecisions(ctx, "manual")
		if err != nil {
			t.Fatal(err)
		}
		labelled := false
		for _, e := range history {
			if e.Type == events.EventTypeMarshalTaskAccepted && e.TaskID == "a" && e.Data["review_omitted"] == true {
				labelled = e.Data["via"] == MarshalChatOrderVia
			}
		}
		if !labelled {
			t.Fatal("a chat-ordered accept is recorded as the owner's own")
		}
	} else {
		if err := stage("build.skip-tests", "a"); err == nil || !strings.Contains(err.Error(), "checks are required") {
			t.Fatalf("governed build skipped checks: %v", err)
		}
		requireStage("build", "a")
		assertState(marshal.HandedIn, marshal.Reviewing)
		if err := stage("accept-unreviewed", "a"); err == nil || !strings.Contains(err.Error(), "review is required") {
			t.Fatalf("governed review was bypassed: %v", err)
		}
		if err := stage("merge", "a"); err == nil {
			t.Fatal("governed task integrated before review")
		}
		requireStage("review", "a")
	}
	assertState(marshal.Accepted, marshal.Reviewing)
	requireStage("merge", "a")
	if marshal.ManualSafeguardsOptional {
		// The default edition's merge of the last task delivers the run:
		// close is optional and, asked again, only says so.
		assertState(marshal.Merged, marshal.Closed)
		requireStage("close", "")
	} else {
		assertState(marshal.Merged, marshal.Verifying)
		if err := stage("close", ""); err == nil || !strings.Contains(err.Error(), "/marshal check") {
			t.Fatalf("governed run delivered before the final check: %v", err)
		}
		requireStage("check", "")
		assertState(marshal.Merged, marshal.Verifying)
		requireStage("close", "")
	}
	assertState(marshal.Merged, marshal.Closed)
	if active, err := r.Store().HasActiveGoalOrRun(ctx, r.ProjectID()); err != nil || active {
		t.Fatalf("closed Manual goal kept the mode locked: %t, %v", active, err)
	}

}

// The owner's direct order needs no requirements, design or architecture turn:
// the goal text alone drafts tasks, and nothing starts until the next command.
func TestManualDirectOrderSkipsPlanningGates(t *testing.T) {
	ctx := t.Context()
	r := browserContextRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	local, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx = local.Context(ctx)
	goal, err := r.CommandCreateGoal(ctx, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-do", IdempotencyKey: "do"}, "Fix the typo in the README")
	if err != nil {
		t.Fatal(err)
	}
	fixture, _ := marshalFixture(t, 1)
	draft := fixture.Model.(marshalFakeModel).draft
	draft.Plan.ProjectID = projectid.ID(r.ProjectIdentity())
	draft.Tasks[0].Mode = marshal.Native
	spy := &manualPlanningSpy{draft: draft, MarshalModel: fixture.Model, direct: true}
	service := r.Marshal()
	service.Model = spy
	service.ApprovalActor = func(context.Context, string, string) (string, error) { return "owner", nil }
	_, run, err := r.ManualTasks(ctx, service, "direct", goal, "", nil)
	if err != nil || run.State != marshal.Drafting || spy.tasks != 1 || spy.plans != 0 {
		t.Fatalf("direct order tasks = %+v, %v, model=%+v", run, err, spy)
	}
	run, err = service.Approve(ctx, "direct")
	if err != nil || run.State != marshal.Approved || run.Tasks[0].State != marshal.Queued {
		t.Fatalf("direct order approval = %+v, %v", run, err)
	}
	if _, err := service.Execute(ctx, "direct", MarshalTaskBrief, nil); !errors.Is(err, ErrManualStageRequiresOwner) {
		t.Fatalf("direct order advanced without a build command: %v", err)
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
	run, err = executeToDelivery(t, s, ctx, "auto", MarshalTaskBrief, nil)
	if err != nil || run.State != marshal.Verifying || run.Tasks[0].State != marshal.Merged {
		t.Fatalf("Auto did not advance to the delivery decision: %+v, %v", run, err)
	}
}

func TestManualBindApprovedPlanStopsBeforeBuild(t *testing.T) {
	ctx := t.Context()
	database := filepath.Join(t.TempDir(), "state.db")
	s, p := marshalBoundPlanFixture(t, marshal.DefaultSettings().ReworkLimit, database)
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

// Manual stage replies say what happened and the next step in plain words,
// never a bare verdict or decision code.
func TestManualStageRepliesArePlain(t *testing.T) {
	back := manualReviewReply("order-1", marshal.VerdictReturn, marshal.Returned, []string{"the test does not cover zero"})
	if !strings.Contains(back, "sent order-1 back") || !strings.Contains(back, "the test does not cover zero") || !strings.Contains(back, "build order-1") {
		t.Fatalf("return reply %q", back)
	}
	if got := manualReviewReply("order-1", marshal.VerdictAccept, marshal.Accepted, nil); !strings.Contains(got, "/marshal merge order-1") || strings.Contains(got, "accept.") {
		t.Fatalf("accept reply %q", got)
	}
	advice := manualReviewReply("order-1", marshal.VerdictReturn, marshal.HandedIn, []string{"add a test"})
	if marshal.ManualSafeguardsOptional {
		if !strings.Contains(advice, "advice only") || !strings.Contains(advice, "add a test") || !strings.Contains(advice, "/marshal merge order-1") || !strings.Contains(advice, "/marshal build order-1") {
			t.Fatalf("advice reply %q", advice)
		}
	} else if strings.Contains(advice, "advice only") {
		t.Fatalf("governed reply offers advice: %q", advice)
	}
	for decision, words := range manualCheckWords {
		if words == "" || strings.Contains(words, string(decision)) {
			t.Fatalf("check outcome %s reads %q", decision, words)
		}
	}
}

func TestWorkerReasonKeepsTheWholeAnswerOnOneLine(t *testing.T) {
	claim := strings.Repeat("first line words ", 50) + "\n" + strings.Repeat("second line words ", 40) + "END"
	reason := workerReason(marshal.HandIn{Claims: []string{claim}})
	if strings.Contains(reason, "\n") || strings.Contains(reason, "…") || !strings.HasSuffix(reason, "second line words END") {
		t.Fatalf("worker reason = %q", reason)
	}
	long := workerReason(marshal.HandIn{Claims: []string{strings.Repeat("x ", 3000)}})
	if !strings.HasSuffix(long, "…") {
		t.Fatalf("a claim over the limit is not marked cut: %q", long[len(long)-20:])
	}
}

func TestManualTaskSavesPreservePinnedWorkerChoice(t *testing.T) {
	ctx, r, s := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	env := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-save", IdempotencyKey: "save"}
	goal, err := r.CommandCreateGoal(ctx, env, "Two tasks")
	if err != nil {
		t.Fatal(err)
	}
	draft, _, err := r.manualOrderDraft(ctx, s, goal, manualOrderFor("order-1"), nil)
	if err != nil {
		t.Fatal(err)
	}
	spy := &manualPlanningSpy{draft: draft, direct: true}
	s.Model = spy
	id, first, err := r.ManualTasks(ctx, s, "first", goal, "", nil)
	if err != nil || id != "first" {
		t.Fatalf("first save: %q, %v", id, err)
	}
	spy.draft, _, err = r.manualOrderDraft(ctx, s, goal, manualOrderFor("order-2"), &first)
	if err != nil {
		t.Fatal(err)
	}
	var activity []string
	s.RecordActivity = func(line string) { activity = append(activity, line) }
	// "/marshal tasks add order-2": a list drafted for that request only
	// leaves the queued order-1 out; order-1 is kept, never dropped.
	id, second, err := r.ManualTasks(ctx, s, "unused", goal, "add order-2", nil)
	if err != nil || id != "first" || second.PlanID != first.PlanID || len(second.Tasks) != 2 || second.Tasks[0].PlanTaskID != "order-1" {
		t.Fatalf("second save: %q, %+v, %v", id, second.Tasks, err)
	}
	if second.Tasks[0].State != marshal.Queued || second.Tasks[1].State != marshal.Queued {
		t.Fatalf("a new task list dropped a queued task: %+v", second.Tasks)
	}
	if len(activity) != 1 || !strings.Contains(activity[0], "leaves out order-1") || !strings.Contains(activity[0], "/marshal drop") {
		t.Fatalf("owner not told which task the list left out: %q", activity)
	}
	pinned := marshal.WorkerChoice{Provider: second.Tasks[1].Worker, Model: "chosen", ModelArg: "chosen", Effort: "high", EffortArg: "high"}
	saved, rev, err := s.load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	saved.Tasks[1].OwnerWorker, saved.Tasks[1].WorkerChoice = pinned.Provider, &pinned
	if err := s.save(ctx, id, saved, rev); err != nil {
		t.Fatal(err)
	}
	spy.draft.Tasks[0].Title = "Revised order"
	spy.draft.Plan.Tasks[0].Title = "Revised order"
	spy.draft.Plan.Graph, err = plan.BuildGraph(spy.draft.Plan.Tasks)
	if err != nil {
		t.Fatal(err)
	}
	id, third, err := r.ManualTasks(ctx, s, "unused", goal, "", nil)
	if err != nil || id != "first" || len(third.Tasks) != 2 || third.Tasks[1].Title != "Revised order" || third.PlanVersion <= second.PlanVersion {
		t.Fatalf("third save: %q, %+v, %v", id, third.Tasks, err)
	}
	if task := third.Tasks[1]; task.OwnerWorker != pinned.Provider || task.WorkerChoice == nil || *task.WorkerChoice != pinned {
		t.Fatalf("revised task lost its owner choice: %+v, choice = %+v", task, task.WorkerChoice)
	}
}
