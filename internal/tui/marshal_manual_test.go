package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

const manualTestTasks = `{"tasks":[{"id":"docs","title":"Document example","criteria":["readme exists"],"paths":["README.md"],"worker":"codex","mode":"native","checks":[{"command":"test -f README.md","criteria":["readme exists"]}],"instructions":"Write a usage example.","control":"free","expected_output":"Usage example"}]}`

func manualTestModel(t *testing.T, w *Workspace) string {
	return manualTestModelWithTasks(t, w, manualTestTasks, "")
}

func manualTestModelWithTasks(t *testing.T, w *Workspace, tasks, requiredPrompt string) string {
	t.Helper()
	codexHome := t.TempDir()
	// Keep the fake provider's trace in a Codex log directory that the
	// governed filesystem profile permits the provider to write.
	dir := filepath.Join(codexHome, "log")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", codexHome)
	path := filepath.Join(dir, "codex")
	result := func(text string) string {
		raw, err := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": text}})
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("printf '%%s\\n' '%s'\n", raw)
	}
	architecture := `{"title":"Example","purpose":"Describe the interface","summary":"One component","components":[{"id":"docs","name":"Docs","responsibility":"Explain usage","technology":"Markdown","files":["README.md"],"evidence":[]}],"connections":[],"constraints":[],"assumptions":[],"workers":[]}`
	checkRoleFixture(t, w, "codex", "codex-cli 1.0.0")
	script := roleCLI("codex-cli 1.0.0") + `
for arg do if [ "$arg" = "--help" ]; then exit; fi; done
prompt=$(cat)
case "$prompt" in
  *"Write requirements and design notes only"*) echo plan >> "$0.calls"
` + result(`{"requirements":"Document the interface.","design":"Use a short example."}`) + `;;
  *"Prepare a precise architecture DRAFT"*) echo architecture >> "$0.calls"
` + result(architecture) + `;;
  *"Return JSON tasks for this goal"*) echo tasks >> "$0.calls"
    case "$prompt" in
      *"` + requiredPrompt + `"*)
` + result(tasks) + `;;
      *)
` + result(`{"tasks":[]}`) + `;;
    esac;;
  *) echo unexpected >> "$0.calls"; exit 1;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := w.marshalSession()
	m.mu.Lock()
	m.provider = "codex"
	m.architectureBrowser = func(_ context.Context, _ string) error { return nil }
	m.mu.Unlock()
	return path + ".calls"
}

func enableManualPlanningForTest(t *testing.T, w *Workspace) {
	t.Helper()
	if _, err := w.ExecuteCommand(t.Context(), "/marshal settings work-mode manual"); err != nil {
		t.Fatal(err)
	}
}

func TestManualGoalIntakeStopsBeforePlanning(t *testing.T) {
	for _, stage := range []string{"plan", "architecture"} {
		t.Run(stage, func(t *testing.T) {
			w, _ := receiptTestWorkspace(t, "manual-intake")
			ctx := t.Context()
			enableManualPlanningForTest(t, w)
			calls := manualTestModel(t, w)
			const outcome = "Document the interface"
			refused := []string{"/marshal tasks", "/marshal tasks import", "/marshal " + outcome}
			intake := func() (string, error) { return w.manualPlanningCommand(ctx, "goal", outcome, nil) }
			if !marshal.ManualSafeguardsOptional {
				refused = append(refused, "/marshal tasks "+outcome)
				if stage == "plan" {
					intake = func() (string, error) { return w.ExecuteCommand(ctx, "/marshal plan "+outcome) }
				}
			}
			for _, cmd := range refused {
				if _, err := w.ExecuteCommand(ctx, cmd); err == nil {
					t.Fatalf("%q accepted before goal intake", cmd)
				}
			}
			if result, err := intake(); err != nil || !strings.HasPrefix(result, "Goal saved.") {
				t.Fatalf("goal intake = %q, %v", result, err)
			}
			goal, err := w.manualGoal(ctx)
			if err != nil || goal.OriginalRequest != outcome {
				t.Fatalf("saved goal = %+v, %v", goal, err)
			}
			if _, err := w.ExecuteCommand(ctx, "/marshal "+outcome); err == nil || !strings.Contains(err.Error(), "/marshal plan") {
				t.Fatalf("bare goal without explicit planning command: %v", err)
			}
			if _, err := os.Stat(calls); !os.IsNotExist(err) {
				t.Fatalf("expected no model turns before explicit planning: %v", err)
			}
			if _, err := w.ExecuteCommand(ctx, "/marshal plan"); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(calls); err != nil || string(got) != "plan\n" {
				t.Fatalf("model turns = %q, %v", got, err)
			}
		})
	}
}

func TestManualWebTaskActionsFollowActivePlan(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-task-capabilities")
	ctx := t.Context()
	enableManualPlanningForTest(t, w)
	mustRunCapability(t, w, "manual/goal")
	if cap := mustRunCapability(t, w, "manual/architecture"); cap.Target.Kind != "project" {
		t.Fatalf("draft target: %+v", cap)
	}
	if cap, ok := runCapability(w, "manual/plan"); ok {
		t.Fatalf("before a goal is saved, unexpected planning capability: %+v", cap)
	}
	if _, err := w.manualPlanningCommand(ctx, "goal", "Document the interface", nil); err != nil {
		t.Fatal(err)
	}
	mustRunCapability(t, w, "manual/plan")
	mustRunCapability(t, w, "manual/architecture")
	goal, err := w.manualGoal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertTaskActions := func(generate, importDraft bool) {
		t.Helper()
		for op, want := range map[string]bool{"manual/tasks": generate, "manual/tasks.import": importDraft} {
			if _, ok := runCapability(w, op); ok != want {
				t.Fatalf("%s offered = %t, want %t", op, ok, want)
			}
		}
	}
	assertTaskActions(true, false)
	draft := filepath.Join(rt.ProjectRoot(), marshalDraftRelativePath)
	if err := os.MkdirAll(filepath.Dir(draft), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(draft, []byte(manualTestTasks), 0o600); err != nil {
		t.Fatal(err)
	}
	assertTaskActions(true, false)
	if err := os.WriteFile(draft+".ready", []byte("ready\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertTaskActions(true, true)
	if err := os.Remove(draft); err != nil {
		t.Fatal(err)
	}
	assertTaskActions(true, false)
	if err := os.WriteFile(draft, []byte(manualTestTasks), 0o600); err != nil {
		t.Fatal(err)
	}
	p := plan.ExecutionPlan{
		ID: "PLAN-manual", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateReady, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal),
	}
	if err := w.store.SavePlan(ctx, p, 0); err != nil {
		t.Fatal(err)
	}
	assertTaskActions(false, false)
	p.Version, p.State = 2, plan.StateApproved
	p.Routes = map[string]plan.Route{"docs": {Provider: "codex"}}
	if err := w.store.SavePlan(ctx, p, 1); err != nil {
		t.Fatal(err)
	}
	assertTaskActions(false, false)
	mustRunCapability(t, w, "manual/use-plan")

	session := w.marshalSession()
	session.mu.Lock()
	session.runID = "manual-run"
	session.mu.Unlock()
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.Approved, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Queued}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	rev, err := w.store.SetMarshalRun(ctx, rt.ProjectID(), "manual-run", run, 0)
	if err != nil {
		t.Fatal(err)
	}
	if cap := mustRunCapability(t, w, "manual/build"); cap.TaskID != "docs" || cap.Revision != rev {
		t.Fatalf("build capability = %+v", cap)
	}
	if _, ok := runCapability(w, "manual/build.skip-tests"); ok != marshal.ManualSafeguardsOptional {
		t.Fatalf("skip-tests capability = %t", ok)
	}
	if _, ok := runCapability(w, "manual/review"); ok {
		t.Fatal("review offered before a hand-in")
	}
	// Task states move only through their transition table; seed a separate
	// run that is already waiting for the final check.
	run.State = marshal.Verifying
	run.Tasks[0].State = marshal.Merged
	rev, err = w.store.SetMarshalRun(ctx, rt.ProjectID(), "manual-verify", run, 0)
	if err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	session.runID = "manual-verify"
	session.mu.Unlock()
	mustRunCapability(t, w, "manual/check")
	if _, ok := runCapability(w, "manual/close"); ok != marshal.ManualSafeguardsOptional {
		t.Fatalf("delivery capability before final check = %t", ok)
	}
	run.ManualVerificationCommit = "checked"
	if _, err := w.store.SetMarshalRun(ctx, rt.ProjectID(), "manual-verify", run, rev); err != nil {
		t.Fatal(err)
	}
	mustRunCapability(t, w, "manual/close")
}

func TestManualAcceptWithoutReviewRecoversOnlyMatchingPause(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-review-recovery")
	ctx := t.Context()
	enableManualPlanningForTest(t, w)
	if _, err := w.ExecuteCommand(ctx, "/goal create Document the interface"); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := plan.ExecutionPlan{ID: "PLAN-review-recovery", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateApproved, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
	if err := w.store.SavePlan(ctx, p, 0); err != nil {
		t.Fatal(err)
	}
	const runID, op = "recover-review", "manual/accept-unreviewed"
	reviewPause := marshal.Pause{Code: marshal.CodeReviewFailed, Action: marshal.PauseResume, ResumeState: marshal.Reviewing, TaskID: "docs", Reason: "reviewer unavailable"}
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.AwaitingUser, Pause: &reviewPause, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.HandedIn}, {PlanTaskID: "other", State: marshal.HandedIn}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	service, rev := seedMarshalRunForReceiptTest(t, w, runID, run)
	if !marshal.ManualSafeguardsOptional {
		if cap, ok := runCapability(w, op); ok {
			t.Fatalf("governed Manual offered an unreviewed acceptance: %+v", cap)
		}
		return
	}
	cap := mustRunCapability(t, w, op)
	if cap.TaskID != "docs" || cap.Revision != rev {
		t.Fatalf("accept capability = %+v", cap)
	}
	if _, err := w.runManualRunStage(ctx, runID, rev, "accept-unreviewed", "other"); err == nil {
		t.Fatal("another hand-in cleared the review pause")
	}
	stale := runTestAction(t, w, cap, "10112233445566778899aabbccddeeff", webboard.SettingPayload{})
	savePause := func(pause marshal.Pause) {
		t.Helper()
		run.Pause = &pause
		rev, err = w.store.SetMarshalRun(ctx, rt.ProjectID(), runID, run, rev)
		if err != nil {
			t.Fatal(err)
		}
	}
	securityPause := reviewPause
	securityPause.Code, securityPause.Reason = marshal.CodeSecurity, "security hold"
	savePause(securityPause)
	if cap, ok := runCapability(w, op); ok {
		t.Fatalf("offered acceptance during an unrelated pause: %+v", cap)
	}
	if reply := w.webWorkCommand(stale); reply.Status != "refused" {
		t.Fatalf("stale Web click = %+v", reply)
	}
	if _, err := w.runManualRunStage(ctx, runID, rev, "accept-unreviewed", "docs"); err == nil {
		t.Fatal("terminal accept cleared an unrelated pause")
	}
	after, err := service.Snapshot(ctx, runID)
	if err != nil || after.Pause == nil || after.Pause.Code != marshal.CodeSecurity || after.Tasks[0].State != marshal.HandedIn {
		t.Fatalf("unrelated pause or hand-in changed: %+v, %v", after, err)
	}
	savePause(reviewPause)
	if _, err := w.runManualRunStage(ctx, runID, cap.Revision, "accept-unreviewed", "docs"); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("stale revision reached the matching replacement pause: %v", err)
	}
	request := runTestAction(t, w, mustRunCapability(t, w, op), "20112233445566778899aabbccddeeff", webboard.SettingPayload{})
	if reply := w.webWorkCommand(request); reply.Status != "started" {
		t.Fatalf("Web acceptance = %+v", reply)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		receipt := runReceipt(t, w, request)
		if receipt.Status == "applied" {
			if !strings.Contains(receipt.Result, "docs is accepted without review") {
				t.Fatalf("receipt = %+v", receipt)
			}
			break
		}
		if receipt.Status == "refused" || time.Now().After(deadline) {
			t.Fatalf("acceptance did not settle: %+v", receipt)
		}
	}
	after, err = service.Snapshot(ctx, runID)
	if err != nil || after.State != marshal.Reviewing || after.Pause != nil || after.Tasks[0].State != marshal.Accepted || after.Tasks[1].State != marshal.HandedIn {
		t.Fatalf("recovered run = %+v, %v", after, err)
	}
}

func TestManualPlanningOnBothBoards(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-planning")
	ctx := t.Context()
	calls := manualTestModel(t, w)
	if cap, ok := runCapability(w, "manual/goal"); ok {
		t.Fatalf("Manual capability in Auto: %+v", cap)
	}
	enableManualPlanningForTest(t, w)
	w.setMarshalPanel(newMarshalPanel("finished-run", "codex", marshal.Run{
		State: marshal.Closed, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "finished-task", State: marshal.Merged}},
	}, ""))
	if !w.startBackground(ctx, w.followArch) {
		t.Fatal("could not start architecture follower")
	}

	var requestNumber int
	browser := func(op string, payload webboard.SettingPayload) store.WebReceipt {
		t.Helper()
		requestNumber++
		a := runTestAction(t, w, mustRunCapability(t, w, "manual/"+op), fmt.Sprintf("manual-%s-%d", op, requestNumber), payload)
		if result := w.webWorkCommand(a); result.Status != "started" {
			t.Fatalf("Web %s: %+v", op, result)
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			r := runReceipt(t, w, a)
			if r.Status == "applied" {
				return r
			}
			if r.Status == "refused" {
				t.Fatalf("Web %s refused: %+v", op, r)
			}
		}
		t.Fatalf("Web %s result did not settle", op)
		return store.WebReceipt{}
	}
	assertCalls := func(want string) {
		t.Helper()
		got, err := os.ReadFile(calls)
		if err != nil && !(want == "" && os.IsNotExist(err)) || string(got) != want {
			t.Fatalf("model turns = %q, want %q: %v", got, want, err)
		}
	}
	intake := browser("goal", webboard.SettingPayload{Text: "Document the interface"})
	if _, _, live := w.webArchitectureReview(); intake.Code != "applied" || !strings.HasPrefix(intake.Result, "Goal saved.") || live {
		t.Fatalf("goal intake opened an architecture review: %+v", intake)
	}
	assertCalls("")
	if f := webboard.FromBoard(w.webBoardFrame()); f.Top.State == "DONE" || f.Plan.Done != 0 {
		t.Fatalf("old run still shown after saving a goal: %+v / %+v", f.Top, f.Plan)
	}
	browser("plan", webboard.SettingPayload{})
	assertCalls("plan\n")
	if f := webboard.FromBoard(w.webBoardFrame()); !strings.Contains(f.NowLine.FromYou, "Requirements and design saved") {
		t.Fatalf("requirements saved, but From you = %q", f.NowLine.FromYou)
	}
	if !strings.Contains(w.GetUIState().LastOutput, "Requirements and design saved.") {
		t.Fatal("new requirements were absent from Activity after a finished run")
	}
	if _, err := w.ExecuteCommand(ctx, "/marshal plan"); err != nil {
		t.Fatal(err)
	}
	assertCalls("plan\nplan\n")
	if _, err := w.store.GetActivePlan(ctx, rt.Marshal().CanonicalPlanProjectID()); !errors.Is(err, plan.ErrPlanNotFound) {
		t.Fatalf("a requirements turn created a task plan: %v", err)
	}

	// An authenticated review saves acceptance while the planning path stays idle.
	opened := make(chan string, 2)
	w.marshalSession().architectureBrowser = func(_ context.Context, link string) error { opened <- link; return nil }
	receipt := browser("architecture", webboard.SettingPayload{})
	const ready = "Architecture review is ready in the Web Board, Architecture section."
	if receipt.Code != "manual-architecture-ready" || receipt.Result != ready || len(opened) != 0 {
		t.Fatalf("Web review preparation: %+v, %d browser opens", receipt, len(opened))
	}
	link := requireArchitectureReviewURL(t, w)
	state := manualReviewRequest(t, link, false, nil)
	manualReviewRequest(t, link, true, state)
	var architecture *vm.ArchitectureStatus
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		architecture = w.webBoardFrame().Architecture
		if architecture != nil && architecture.Accepted {
			break
		}
	}
	if architecture == nil || !architecture.Accepted || architecture.Revision != 1 {
		t.Fatalf("Board did not follow live architecture acceptance: %+v", architecture)
	}
	assertCalls("plan\nplan\narchitecture\n")
	if w.planning.Load() {
		t.Fatal("architecture acceptance started task planning")
	}
	const openedReadOnly = "Opened the accepted architecture in the Web Board, read only."
	if text, err := w.ExecuteCommand(ctx, "/marshal architecture"); err != nil || text != openedReadOnly {
		t.Fatalf("Manual architecture command: %q, %v", text, err)
	}
	link, readOnly, live := w.webArchitectureReview()
	if !live || !readOnly {
		t.Fatal("the Board did not pick up the read-only Manual review")
	}
	select {
	case target := <-opened:
		assertArchitectureBoardTarget(t, target, link)
	default:
		t.Fatal("the Manual stage did not open the Web Board")
	}
	if state := manualReviewRequest(t, link, false, nil); state["read_only"] != true {
		t.Fatalf("saved architecture reopened mutable: %+v", state)
	}
	assertCalls("plan\nplan\narchitecture\n")

	// A native publication or recovered approval cannot grant the next stage.
	if w.importWatchedMarshalDraft(ctx, w.marshalSession(), "late", "codex", []byte(manualTestTasks)) {
		t.Fatal("late watched draft was imported")
	}
	req := permission.Request{RunID: "late", ProposalID: "recovered-approval", Object: "/marshal approve"}
	if err := w.applyMarshalProposal(withOwnerActionContext(ctx), req); err == nil {
		t.Fatal("recovered approval was applied")
	}
	browser("tasks", webboard.SettingPayload{})
	assertCalls("plan\nplan\narchitecture\ntasks\n")
	browser("approve", webboard.SettingPayload{})
	m := w.marshalSession()
	m.mu.Lock()
	runID := m.runID
	m.mu.Unlock()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		run, err := rt.Marshal().Snapshot(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		if run.State == marshal.Approved {
			if len(run.Tasks) != 1 || run.Tasks[0].State != marshal.Queued || run.ExecutionID != "" {
				t.Fatalf("approval launched a worker: %+v", run)
			}
			assertCalls("plan\nplan\narchitecture\ntasks\n")
			return
		}
	}
	t.Fatal("approval did not commit")
}

func TestManualDraftHasNoChatApprovalGate(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	t.Cleanup(w.Close)
	run := marshal.Run{State: marshal.Drafting, PlanID: "plan", Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Queued}}}
	if got := w.ownerGates(newMarshalPanel("run", "", run, "tasks saved")); (len(got) == 1) != ownerPlanGate {
		t.Fatalf("Auto plan gates = %+v", got)
	}
	run.Settings.WorkMode = marshal.WorkModeManual
	if got := w.ownerGates(newMarshalPanel("run", "", run, "tasks saved")); len(got) != 0 {
		t.Fatalf("Manual plan offers chat approval: %+v", got)
	}
}

func TestManualGoalCancellationAcrossSessions(t *testing.T) {
	first, rt := receiptTestWorkspace(t, "original")
	enableManualPlanningForTest(t, first)
	ctx := t.Context()
	if _, err := first.ExecuteCommand(ctx, "/goal create Document the interface"); err != nil {
		t.Fatal(err)
	}
	goal, err := first.manualGoal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reopened := NewWorkspace(rt.Store(), rt.ProjectID(), "reopened")
	reopened.AttachRuntime(rt, projectid.ID(rt.ProjectIdentity()))
	t.Cleanup(reopened.Close)
	run := func(command, want string) {
		t.Helper()
		if result, err := reopened.ExecuteCommand(ctx, command); err != nil || !strings.Contains(result, want) {
			t.Fatalf("%s = %q, %v", command, result, err)
		}
	}
	run("/goal cancel change direction", "Document the interface")
	if _, err := first.ExecuteCommand(ctx, "/goal edit Document usage"); err != nil {
		t.Fatal(err)
	}
	run("/goal cancel confirm", "The goal changed")
	run("/goal cancel change direction", "Document usage")
	run("/goal cancel confirm", "The goal was cancelled.")
	cancelled, err := rt.Store().GetActiveGoalContract(ctx, goal.SessionID)
	if err != nil || cancelled.Revision != goal.Revision+2 || cancelled.Confirmation != model.ConfirmationCancelled {
		t.Fatalf("original goal head = %+v, %v", cancelled, err)
	}
	run("/goal create Describe the API", "Goal saved.")
}

type authenticatedManualClient struct {
	control.Client
	local *app.LocalControl
}

func (c authenticatedManualClient) Submit(ctx context.Context, command control.Command) (control.Receipt, error) {
	return c.Client.Submit(c.local.Context(ctx), command)
}

func (c authenticatedManualClient) SessionOperation(ctx context.Context, command control.SessionCommand) (control.SessionReply, error) {
	return c.Client.(control.SessionClient).SessionOperation(c.local.Context(ctx), command)
}

func TestDetachedManualPlanningUsesAuthenticatedHost(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "terminal")
	enableManualPlanningForTest(t, w)
	ctx := t.Context()
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	board, err := StartHostBoard(ctx, rt, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(board.Close)
	calls := manualTestModel(t, board.workspace)
	observer, err := app.Open(ctx, rt.ProjectRoot())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = observer.Close() })
	if observer.IsLifecycleOwner() {
		t.Fatal("terminal unexpectedly owns the lifecycle")
	}
	terminal := NewWorkspace(observer.Store(), observer.ProjectID(), "reopened-terminal")
	terminal.AttachRuntime(observer, projectid.ID(observer.ProjectIdentity()))
	terminal.UseHostBoard(func(context.Context) (string, error) { return board.Link() })
	t.Cleanup(terminal.Close)
	opened := ""
	terminal.marshalSession().architectureBrowser = func(_ context.Context, link string) error {
		opened = link
		return nil
	}
	terminal.executionClient = host
	if _, err := terminal.manualPlanningCommand(ctx, "goal", "Document the interface", nil); !errors.Is(err, model.ErrUnauthorized) {
		t.Fatalf("unauthenticated goal intake = %v", err)
	}
	local, err := rt.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	terminal.executionClient = authenticatedManualClient{Client: host, local: local}
	terminal.followHostView(terminal.executionClient)
	if out, err := terminal.manualPlanningCommand(ctx, "goal", "Document the interface", nil); err != nil || !strings.Contains(out, "Goal saved.") {
		t.Fatalf("host goal intake = %q, %v", out, err)
	}
	for _, step := range []struct{ command, want string }{
		{"/marshal plan", "Requirements and design saved."},
		{"/marshal architecture", "Architecture review is ready"},
		{"/marshal tasks", "Tasks saved"},
	} {
		result, err := terminal.ExecuteCommand(ctx, step.command)
		if err != nil || !strings.Contains(result, step.want) {
			t.Fatalf("%s = %q, %v", step.command, result, err)
		}
	}
	link := requireArchitectureReviewURL(t, board.workspace)
	target := assertArchitectureBoardTarget(t, opened, link)
	if target.Host != board.server.Addr() {
		t.Fatalf("the terminal opened %q instead of the host's Board", target.Host)
	}
	manualReviewRequest(t, link, false, nil)
	if calls, err := os.ReadFile(calls); err != nil || string(calls) != "plan\narchitecture\ntasks\n" {
		t.Fatalf("host model turns = %q, %v", calls, err)
	}
	drafted := func(p *MarshalPanel) bool {
		return p != nil && p.State == marshal.Drafting && p.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && len(p.Tasks) == 1
	}
	for deadline := time.Now().Add(10 * time.Second); !drafted(terminal.marshalPanel()) && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	if panel := terminal.marshalPanel(); !drafted(panel) {
		t.Fatalf("terminal did not project the host's draft: %+v", panel)
	}
	goal, err := rt.ManualGoal(ctx)
	if err != nil || goal.SessionID != terminal.sessionID {
		t.Fatalf("host saved goal = %+v, %v", goal, err)
	}
}

type blockedManualArchitectureClient struct {
	control.Client
	started chan control.Command
	release chan struct{}
}

func (c blockedManualArchitectureClient) Submit(ctx context.Context, command control.Command) (control.Receipt, error) {
	select {
	case c.started <- command:
	case <-ctx.Done():
		return control.Receipt{}, ctx.Err()
	}
	select {
	case <-c.release:
		return control.Receipt{State: control.Completed, ManualPlanning: &control.ManualPlanningResult{Text: "Review ready."}}, nil
	case <-ctx.Done():
		return control.Receipt{}, ctx.Err()
	}
}

// Since v0.9.2 ("Say it in the chat") the Manual buttons are chat
// sentences, and since v0.9.4 (one screen, few keys) Home has no stage key:
// a on Manual Home with no architecture card starts no review and returns
// at once (the chat-driven stage runs in the background, see
// TestManualChatProposalStagesAndOrders).
func TestManualHomeArchitectureRunsInBackground(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "home")
	stubRoleModels(t, w, "codex")
	enableManualPlanningForTest(t, w)
	if _, err := w.manualPlanningCommand(t.Context(), "goal", "Document the interface", nil); err != nil {
		t.Fatal(err)
	}
	client := blockedManualArchitectureClient{started: make(chan control.Command, 1), release: make(chan struct{})}
	w.executionClient = client
	defer close(client.release)
	handled := make(chan bool, 1)
	go func() { handled <- w.handleHomeKey(KeyEvent{Type: KeyRune, Rune: 'a'}) }()
	select {
	case <-handled:
	case <-time.After(5 * time.Second):
		t.Fatal("Home waited on a")
	}
	select {
	case command := <-client.started:
		t.Fatalf("a on Manual Home started a stage: %+v", command)
	case <-time.After(200 * time.Millisecond):
	}
}

func manualReviewRequest(t *testing.T, link string, accept bool, state map[string]any) map[string]any {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	token := u.Query().Get("token")
	u.Path, u.RawQuery = "/api/review", ""
	method, body := http.MethodGet, ""
	if accept {
		method = http.MethodPost
		fields := map[string]any{"protocol_version": architecturereview.Version, "action": "approve"}
		for _, key := range []string{"revision", "digest", "ui_digest", "language", "builders_digest"} {
			fields[key] = state[key]
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		body = string(raw)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, u.String(), strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	reply, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer reply.Body.Close()
	var packet map[string]any
	if err := json.NewDecoder(reply.Body).Decode(&packet); err != nil || reply.StatusCode != http.StatusOK {
		t.Fatalf("architecture review returned %s: %+v %v", reply.Status, packet, err)
	}
	return packet
}

// A TUI attached to a separate host submits a Manual stage over a request
// the host runs on: the command lane's deadline must not cancel that request
// (the host would stop the stage), while the owner's stop still does.
func TestDetachedManualSubmitOutlivesCommandDeadline(t *testing.T) {
	client := blockedManualArchitectureClient{started: make(chan control.Command, 1), release: make(chan struct{})}
	w := &Workspace{executionClient: client}
	deadline, cancelDeadline := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelDeadline()
	go func() {
		<-client.started
		<-deadline.Done()
		time.Sleep(20 * time.Millisecond)
		close(client.release)
	}()
	result, err := w.submitManualPlanning(deadline, app.CommandEnvelope{IdempotencyKey: "k1"}, "build", "T1")
	if err != nil || result.Text != "Review ready." {
		t.Fatalf("stage cut by the command deadline: %+v, %v", result, err)
	}

	stopped := blockedManualArchitectureClient{started: make(chan control.Command, 1), release: make(chan struct{})}
	defer close(stopped.release)
	w.executionClient = stopped
	owner, stop := context.WithCancel(context.Background())
	go func() { <-stopped.started; stop() }()
	if _, err := w.submitManualPlanning(owner, app.CommandEnvelope{IdempotencyKey: "k2"}, "build", "T1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("owner stop did not end the stage: %v", err)
	}
}

func TestManualWebArchitectureWithoutGoal(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-project-architecture")
	enableManualPlanningForTest(t, w)
	calls := manualTestModel(t, w)
	cap := mustRunCapability(t, w, "manual/architecture")
	action := runTestAction(t, w, cap, "project-architecture", webboard.SettingPayload{})
	if got := w.webWorkCommand(action); got.Status != "started" {
		t.Fatalf("draft request = %+v", got)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		r := runReceipt(t, w, action)
		if r.Code == "manual-architecture-ready" {
			break
		}
		if r.Status == "refused" || time.Now().After(deadline) {
			t.Fatalf("draft result = %+v", r)
		}
	}
	if got, err := os.ReadFile(calls); err != nil || string(got) != "architecture\n" {
		t.Fatalf("model turns = %q, %v", got, err)
	}
	ctx := t.Context()
	if _, err := w.manualGoal(ctx); !errors.Is(err, model.ErrGoalNotFound) {
		t.Fatalf("project draft should leave the goal empty: %v", err)
	}
	if status, err := rt.ArchitectureReviewStatus(ctx); err != nil || !status.Exists || status.Accepted {
		t.Fatalf("project review status = %+v, %v", status, err)
	}
	link := requireArchitectureReviewURL(t, w)
	manualReviewRequest(t, link, true, manualReviewRequest(t, link, false, nil))
	if _, digest := rt.AcceptedArchitecture(ctx); digest == "" {
		t.Fatal("accepted project map was not saved")
	}
	if _, err := w.ExecuteCommand(ctx, "/marshal architecture"); err != nil {
		t.Fatal(err)
	}
	link, readOnly, live := w.webArchitectureReview()
	if !live || !readOnly || manualReviewRequest(t, link, false, nil)["read_only"] != true {
		t.Fatal("accepted map did not reopen read only")
	}
}
