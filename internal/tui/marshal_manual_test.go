package tui

import (
	"context"
	"database/sql"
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

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

const manualTestTasks = `{"tasks":[{"id":"docs","title":"Document example","criteria":["readme exists"],"paths":["README.md"],"worker":"codex","mode":"native","checks":[{"command":"test -f README.md","criteria":["readme exists"]}],"instructions":"Write a usage example.","control":"free","expected_output":"Usage example"}]}`

func manualTestModel(t *testing.T, w *Workspace) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "codex")
	result := func(text string) string {
		raw, err := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": text}})
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("printf '%%s\\n' '%s'\n", raw)
	}
	architecture := `{"title":"Example","purpose":"Describe the interface","summary":"One component","components":[{"id":"docs","name":"Docs","responsibility":"Explain usage","technology":"Markdown","files":["README.md"],"evidence":[]}],"connections":[],"constraints":[],"assumptions":[],"workers":[]}`
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then printf 'codex-cli 1.0.0\n'; exit; fi
prompt=$(cat)
case "$prompt" in
  *"Write requirements and design notes only"*) echo plan >> "$0.calls"
` + result(`{"requirements":"Document the interface.","design":"Use a short example."}`) + `;;
  *"Prepare a precise architecture DRAFT"*) echo architecture >> "$0.calls"
` + result(architecture) + `;;
  *"Return JSON tasks for this goal"*) echo tasks >> "$0.calls"
` + result(manualTestTasks) + `;;
  *) echo unexpected >> "$0.calls"; exit 1;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := w.marshalSession()
	m.provider = "codex"
	m.architectureBrowser = func(_ context.Context, _ string) error { return nil }
	return path + ".calls"
}

func enableManualPlanningForTest(t *testing.T, w *Workspace) {
	t.Helper()
	ctx, rt := t.Context(), w.runtime
	settings, err := w.store.GetMarshalSettings(ctx, rt.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.store.SetMarshalSettings(ctx, rt.ProjectID(), settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	// Test-only activation of the persisted value.
	db, err := sql.Open("sqlite", filepath.Join(rt.ProjectRoot(), statepath.DirName, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, `UPDATE marshal_settings SET data_json=json_set(data_json,'$.work_mode','manual')`); err != nil {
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
			for _, cmd := range []string{"/marshal tasks " + outcome, "/marshal tasks", "/marshal tasks import", "/marshal " + outcome} {
				if _, err := w.ExecuteCommand(ctx, cmd); err == nil {
					t.Fatalf("%q accepted before goal intake", cmd)
				}
			}
			if result, err := w.ExecuteCommand(ctx, "/marshal "+stage+" "+outcome); err != nil || !strings.HasPrefix(result, "Goal saved.") {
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
	if _, err := w.ExecuteCommand(ctx, "/goal create Document the interface"); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertTaskActions := func(want bool) {
		t.Helper()
		for _, op := range []string{"manual/tasks", "manual/tasks.import"} {
			if _, ok := runCapability(w, op); ok != want {
				t.Fatalf("%s offered = %t, want %t", op, ok, want)
			}
		}
	}
	assertTaskActions(true)
	p := plan.ExecutionPlan{
		ID: "PLAN-manual", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateReady, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal),
	}
	if err := w.store.SavePlan(ctx, p, 0); err != nil {
		t.Fatal(err)
	}
	assertTaskActions(false)
	p.Version, p.State = 2, plan.StateApproved
	p.Routes = map[string]plan.Route{"docs": {Provider: "codex"}}
	if err := w.store.SavePlan(ctx, p, 1); err != nil {
		t.Fatal(err)
	}
	assertTaskActions(false)
	mustRunCapability(t, w, "manual/use-plan")
}

func TestManualPlanningOnBothBoards(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-planning")
	ctx := t.Context()
	calls := manualTestModel(t, w)
	if cap, ok := runCapability(w, "manual/goal"); ok {
		t.Fatalf("Manual capability in Auto: %+v", cap)
	}
	if _, err := w.ExecuteCommand(ctx, "/marshal settings work-mode manual"); !errors.Is(err, marshal.ErrManualWorkModeUnavailable) {
		t.Fatalf("settings admitted Manual: %v", err)
	}
	enableManualPlanningForTest(t, w)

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
	// Before intake, the architecture action only saves the goal.
	intake := browser("architecture", webboard.SettingPayload{Text: "Document the interface"})
	if intake.Code != "applied" || !strings.HasPrefix(intake.Result, "Goal saved.") || w.webManualArchitectureLink(intake) != "" {
		t.Fatalf("goal intake opened an architecture review: %+v", intake)
	}
	assertCalls("")
	browser("plan", webboard.SettingPayload{})
	assertCalls("plan\n")
	if _, err := w.ExecuteCommand(ctx, "/marshal plan"); err != nil {
		t.Fatal(err)
	}
	assertCalls("plan\nplan\n")
	if _, err := w.store.GetActivePlan(ctx, rt.Marshal().CanonicalPlanProjectID()); !errors.Is(err, plan.ErrPlanNotFound) {
		t.Fatalf("a requirements turn created a task plan: %v", err)
	}

	// An authenticated review saves acceptance while the planning path stays idle.
	receipt := browser("architecture", webboard.SettingPayload{})
	link := w.webManualArchitectureLink(receipt)
	if link == "" {
		t.Fatal("review link missing")
	}
	state := manualReviewRequest(t, link, false, nil)
	manualReviewRequest(t, link, true, state)
	assertCalls("plan\nplan\narchitecture\n")
	if w.planning.Load() {
		t.Fatal("architecture acceptance started task planning")
	}
	if _, err := w.ExecuteCommand(ctx, "/marshal architecture"); err != nil {
		t.Fatal(err)
	}
	if state := manualReviewRequest(t, w.architectureLink(), false, nil); state["read_only"] != true {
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
