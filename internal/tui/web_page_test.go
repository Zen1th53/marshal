package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webPage is the browser's side of a workspace's Web Board: it has opened the
// link and knows only what the server answers.
type webPage struct {
	t               *testing.T
	server          *webboard.Server
	origin, session string
	requests        int
}

func openWebPage(t *testing.T, w *Workspace) *webPage {
	t.Helper()
	server, err := w.webBoardServer()
	if err != nil {
		t.Fatal(err)
	}
	link, err := server.Link()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal("invalid Board link")
	}
	p := &webPage{t: t, server: server, origin: "http://" + u.Host, session: u.Query().Get("t")}
	var opened struct{ Session string }
	if code := p.request("POST", "/api/session", nil, &opened); code != http.StatusOK || opened.Session == "" {
		t.Fatalf("the link did not open: %d", code)
	}
	p.session = opened.Session
	return p
}

func (p *webPage) request(method, path string, body, out any) int {
	p.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		p.t.Fatal(err)
	}
	q := httptest.NewRequestWithContext(p.t.Context(), method, p.origin+path, bytes.NewReader(data))
	q.Header.Set("Authorization", "Bearer "+p.session)
	q.Header.Set("Origin", p.origin)
	q.Header.Set("Sec-Fetch-Site", "same-origin")
	q.Header.Set("Content-Type", "application/json")
	answer := httptest.NewRecorder()
	p.server.Handler().ServeHTTP(answer, q)
	if err := json.Unmarshal(answer.Body.Bytes(), out); err != nil {
		p.t.Fatalf("%s: %d: %v", path, answer.Code, err)
	}
	return answer.Code
}

func (p *webPage) frame() webboard.Frame {
	p.t.Helper()
	var f webboard.Frame
	if code := p.request("GET", "/api/board", nil, &f); code != http.StatusOK {
		p.t.Fatalf("the Board answered %d", code)
	}
	return f
}

func (p *webPage) offered(op, target string) (webboard.SettingCapability, bool) {
	p.t.Helper()
	f := p.frame()
	if f.SettingsActions == nil {
		return webboard.SettingCapability{}, false
	}
	i := slices.IndexFunc(f.SettingsActions.Capabilities, func(c webboard.SettingCapability) bool {
		return c.Op == op && (target == "" || c.Target.ID == target)
	})
	if i < 0 {
		return webboard.SettingCapability{}, false
	}
	return f.SettingsActions.Capabilities[i], true
}

func (p *webPage) waitOffered(op, target string) webboard.SettingCapability {
	p.t.Helper()
	var c webboard.SettingCapability
	waitUntil(p.t, op+" on the page", func() (ok bool) { c, ok = p.offered(op, target); return ok })
	return c
}

// webAnswer is what an action gives back: a preview to confirm, a refusal, or
// the record of the request.
type webAnswer struct {
	Status, Text, Result string
	Confirmation         *webboard.Confirmation
}

// press asks for an action and confirms it, as the page does. The first
// refusal ends it.
func (p *webPage) press(c webboard.SettingCapability, payload webboard.SettingPayload) (int, webAnswer) {
	p.t.Helper()
	p.requests++
	body := struct {
		Action string `json:"action"`
		Token  string `json:"token"`
		webboard.Command
	}{"cmd", c.Token, webboard.Command{RequestID: fmt.Sprintf("%032x", p.requests), ProjectID: p.frame().SettingsActions.ProjectID,
		Target: c.Target, Op: c.Op, Revision: c.Revision, RunID: c.RunID, AttemptID: c.AttemptID, Payload: payload, Preview: true}}
	var shown webAnswer
	if code := p.request("POST", "/api/act", body, &shown); code != http.StatusOK || shown.Confirmation == nil {
		return code, shown
	}
	now, ok := p.offered(c.Op, c.Target.ID)
	if !ok {
		p.t.Fatalf("%s is gone between the preview and the confirmation", c.Op)
	}
	body.Preview, body.Confirmation, body.Token = false, shown.Confirmation, now.Token
	var done webAnswer
	code := p.request("POST", "/api/act", body, &done)
	return code, done
}

// The owner approves a plan on the page and then, in a run at work, a task. Both
// reach the records that the terminal writes, and the evidence that the page
// shows beside the task is of the run that asks.
func TestWebApprovesAPlanAndThenItsTask(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "web-approvals")
	ctx := t.Context()
	enableManualPlanningForTest(t, w)
	if _, err := w.ExecuteCommand(ctx, "/goal create Document the interface"); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := plan.ExecutionPlan{ID: "PLAN-web", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateReady, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
	if err := w.store.SavePlan(ctx, p, 0); err != nil {
		t.Fatal(err)
	}
	head, err := exec.Command("git", "-C", rt.ProjectRoot(), "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.Drafting, BaseCommit: strings.TrimSpace(string(head)), Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "docs", Title: "Write the notes", Worker: "codex", Mode: marshal.Native, State: marshal.Queued, Files: []string{"README.md"},
			Checks: []marshal.Check{{Command: "go test ./..."}}}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	service, _ := seedMarshalRunForReceiptTest(t, w, "web-run", run)
	page := openWebPage(t, w)

	if code, answer := page.press(page.waitOffered("manual/approve", "web-run"), webboard.SettingPayload{}); code != http.StatusOK || answer.Status == "refused" {
		t.Fatalf("plan approval: %d %+v", code, answer)
	}
	var now marshal.Run
	waitUntil(t, "the approved plan", func() bool {
		now, err = service.Snapshot(ctx, "web-run")
		return err == nil && now.State == marshal.Approved
	})
	waitUntil(t, "the approval to leave the page", func() bool { _, ok := page.offered("manual/approve", ""); return !ok })

	service, _ = seedMarshalRunForReceiptTest(t, w, "web-task", marshal.Run{State: marshal.Dispatching, BaseCommit: run.BaseCommit,
		Tasks: []marshal.Task{{PlanTaskID: "docs", Worker: "codex", Mode: marshal.Governed, State: marshal.Dispatched}}})
	if now, err = service.Snapshot(ctx, "web-task"); err != nil {
		t.Fatal(err)
	}
	manager := rt.Execution().Engine().ApprovalManager()
	asked, err := manager.RequestApproval(execution.ApprovalRequest{RunID: "execution", TaskID: "docs", PlanID: now.PlanID, PlanVersion: now.PlanVersion, OperationType: "TASK_EXECUTE", TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	authority := w.controlSource().Authority.(*runtimeControlAuthority)
	if err := rt.Execution().Engine().RunStore().CreateRun(ctx, execution.ExecutionRun{RunID: "execution", SessionID: authority.sessionID, ProjectID: service.CanonicalPlanProjectID(),
		PlanID: now.PlanID, PlanVersion: now.PlanVersion, BaseCommit: now.BaseCommit, Delivery: execution.DeliveryPreserveBranch, State: execution.RunNeedsApproval,
		Tasks: map[string]execution.TaskExecution{"docs": {TaskID: "docs", AssignedHarness: "codex", State: execution.TaskNeedsApproval, ApprovalID: asked.ApprovalID}}}); err != nil {
		t.Fatal(err)
	}
	if err := rt.RecordApprovalOpened(ctx, "web-task", *asked); err != nil {
		t.Fatal(err)
	}
	offer := page.waitOffered("task/approve-task", "docs")
	if offer.ApprovalID != asked.ApprovalID || offer.RunID != "web-task" {
		t.Fatalf("the page offers %+v", offer)
	}
	var evidence struct {
		Run   string
		Tasks []struct{ Task string }
	}
	if code := page.request("GET", "/api/details?run=web-task", nil, &evidence); code != http.StatusOK || evidence.Run != offer.RunID || len(evidence.Tasks) != 1 || evidence.Tasks[0].Task != "docs" {
		t.Fatalf("evidence: %d %+v", code, evidence)
	}
	if code, answer := page.press(offer, webboard.SettingPayload{ApprovalID: offer.ApprovalID}); code != http.StatusOK || answer.Status == "refused" {
		t.Fatalf("task approval: %d %+v", code, answer)
	}
	waitUntil(t, "the approved task", func() bool {
		got, err := manager.GetApproval(asked.ApprovalID)
		return err == nil && got.Status == execution.ApprovalApproved
	})
	waitUntil(t, "the task's approval to leave the page", func() bool { _, ok := page.offered("task/approve-task", ""); return !ok })
}

// A goal that the terminal starts locks the work mode on the page, with the
// reason, and refuses a page that still shows the buttons. The end of the goal
// opens it again.
func TestWebWorkModeFollowsTheTerminalsGoal(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "web-work-mode")
	ctx := t.Context()
	enableManualPlanningForTest(t, w)
	page := openWebPage(t, w)
	mode := func() (value, locked string) {
		for _, row := range page.frame().Settings.Rows {
			if row.Key == "work-mode" {
				value, locked = row.Value, row.LockedReason
			}
		}
		return value, locked
	}
	// The rows come from the Board's background read, which runs every 30 s.
	probe := func() { w.refreshV2Marshal(ctx, w.v2ProbeInput(v2Chat{})) }
	earlier := page.waitOffered("settings/set", "work-mode")
	if _, locked := mode(); locked != "" {
		t.Fatalf("locked without a goal: %q", locked)
	}
	if _, err := w.ExecuteCommand(ctx, "/goal create Document the interface"); err != nil {
		t.Fatal(err)
	}
	probe()
	waitUntil(t, "the lock on the page", func() bool {
		_, offered := page.offered("settings/set", "work-mode")
		_, locked := mode()
		return !offered && locked == marshal.ErrWorkModeLocked.Error()
	})
	if code, answer := page.press(earlier, webboard.SettingPayload{Key: "work-mode", Value: "auto"}); code != http.StatusConflict || answer.Status != "refused" {
		t.Fatalf("a page with the earlier buttons: %d %+v", code, answer)
	}
	if value, _ := mode(); value != "manual" {
		t.Fatalf("the refused change gave %q", value)
	}
	if _, err := w.ExecuteCommand(ctx, "/goal cancel Work no longer needed"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecuteCommand(ctx, "/goal cancel confirm"); err != nil {
		t.Fatal(err)
	}
	if code, answer := page.press(page.waitOffered("settings/set", "work-mode"), webboard.SettingPayload{Key: "work-mode", Value: "auto"}); code != http.StatusOK || answer.Status == "refused" {
		t.Fatalf("after the goal: %d %+v", code, answer)
	}
	probe()
	waitUntil(t, "the new work mode", func() bool { value, locked := mode(); return value == "auto" && locked == "" })
}

// listHost is a host with these conversations.
type listHost struct {
	*journalHost
	list control.SessionList
}

func (h *listHost) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if _, ok := c.Operation.(control.ListSessions); ok {
		return control.SessionReply{State: control.Completed, Sessions: &h.list}, nil
	}
	return h.journalHost.SessionOperation(ctx, c)
}

// /sessions ordered from the Web answers with the list as text and opens no list
// on the terminal's screen.
func TestSessionsOrderedFromTheWebGivesText(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "web-sessions")
	t.Cleanup(w.Close)
	at := time.Date(2025, 3, 4, 12, 0, 0, 0, time.Local)
	host := &listHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}, list: control.SessionList{
		Sessions: []control.SessionEntry{
			{Session: "chat-1", Provider: "codex", Title: "The first question", UpdatedAt: at, Open: new(true)},
			{Session: "chat-2", Provider: "claude", Title: "Another", OwnName: "Release notes", Pinned: true, UpdatedAt: at},
			{Session: "chat-3", Provider: "claude", UpdatedAt: at, Recovery: control.SessionRecovery{State: "refused"}},
		}, More: true}}
	w.executionClient = host
	web := context.WithValue(t.Context(), commandSourceKey{}, commandSourceWeb)
	text, err := w.cmd.Handle(web, "/sessions")
	want := strings.Join([]string{
		"Conversations of this project (3):",
		"  The first question · Codex · open now",
		"    /sessions open chat-1",
		"  Pinned · Release notes · Claude · 4 Mar 2025",
		"    /sessions open chat-2",
		"  Without a title · Claude · 4 Mar 2025, not continued",
		"    /sessions open chat-3",
		"  Older conversations are not shown.",
	}, "\n")
	if err != nil || strings.TrimSpace(text) != want {
		t.Errorf("%v, text\n%s\nwant\n%s", err, text, want)
	}
	if w.palette.IsOpen() {
		t.Error("the terminal opened a list")
	}
	host.list = control.SessionList{Sessions: []control.SessionEntry{}}
	if text, err := w.cmd.Handle(web, "/sessions"); err != nil || strings.TrimSpace(text) != "This project has no conversation yet." {
		t.Errorf("without a conversation: %q, %v", text, err)
	}
}

// The Web gives the command that signs a provider in, and starts nothing.
func TestWebSignInGivesTheCommand(t *testing.T) {
	w, providers := teamWorkspace(t, "web-sign-in")
	s := w.v2ReadyState()
	s.mu.Lock()
	s.signedOut = []string{"agy"}
	s.mu.Unlock()
	action := runTestAction(t, w, mustTeamCapability(t, w, "team/provider.signin.start", "agy"), "40112233445566778899aabbccddeeff", webboard.SettingPayload{Provider: "agy"})
	_, before := providers.calls()
	const want = "To sign in to agy, type  marshal agy login  in a terminal in this project's folder. Marshal checks agy again when it ends."
	if r := w.webTeamCommand(action); r.Status != "done" || r.Text != want {
		t.Errorf("answered %+v", r)
	}
	if r := teamReceipt(t, w, action); r.Status != "applied" || r.Result != want || !slices.Equal(r.Effects, []string{"provider-signin-command"}) {
		t.Errorf("receipt %+v", r)
	}
	if _, after := providers.calls(); len(after) != len(before) {
		t.Errorf("the click ran %v", after)
	}
}

// The machine's warning that the host has for its conversation is in the frame
// of the page while it stands.
func TestWebShowsTheMachineWarningOfAHostedConversation(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "web-machine-warning")
	t.Cleanup(w.Close)
	host := &composerHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}}
	warn := func(warnings ...control.HostWarning) {
		host.mu.Lock()
		host.facts.Signals.Warnings = warnings
		host.mu.Unlock()
	}
	warn(control.HostWarning{Rule: "memory_available_low", Reason: "Memory is running low", Reading: "3 GB of 66 GB memory free", Suggestion: "Close programs you do not need, or use fewer workers"})
	host.turn(1)
	w.executionClient = host
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	page := openWebPage(t, w)
	var got []webboard.ConversationWarning
	read := func() bool {
		f := page.frame()
		if f.Conversation == nil || f.Conversation.Facts == nil {
			return false
		}
		got = f.Conversation.Facts.Signals.Warnings
		return true
	}
	waitUntil(t, "the warning", func() bool { return read() && len(got) == 1 })
	if want := (webboard.ConversationWarning{Rule: "memory_available_low", Reason: "Memory is running low", Reading: "3 GB of 66 GB memory free", Suggestion: "Close programs you do not need, or use fewer workers"}); got[0] != want {
		t.Errorf("the page gets %+v", got[0])
	}
	warn()
	host.turn(2)
	waitUntil(t, "the end of the warning", func() bool { return read() && len(got) == 0 })
}
