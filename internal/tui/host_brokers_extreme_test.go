//go:build linux && !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

func TestHostGoalProposalRefreshesBoardProjection(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-host-goal", false)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	cfg := bindWorkspaceMCP(t, w)
	receipt := submitMCP(t, cfg, `{"submission_id":"goal","proposal":{"action":"goal","value":"Fix the calculator and document its tests","criteria":"[\"Calculator tests pass\"]"}}`)
	if receipt.State != "applied" {
		t.Fatalf("Goal was not applied: %+v", receipt)
	}
	chatWaitFor(t, "host Goal projection", func() bool {
		goal := w.GetUIState().Goal
		return goal.DesiredOutcome == "Fix the calculator and document its tests" && goal.Confirmation.Settled()
	})
}

func TestHostProposalLeaseSurvivesTUIDetach(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-host-lease", false)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	cfg := bindWorkspaceMCP(t, w)
	lease := w.proposalMCP.active
	before := lease.id
	receipt := submitMCP(t, cfg, `{"submission_id":"detach-setting","proposal":{"action":"setting","key":"acceptance-mode","value":"marshal"}}`)
	if receipt.OccurrenceID == "" {
		t.Fatal("submission has no durable receipt")
	}
	w.saveProposalRefusalReceipt(t.Context(), receipt.OccurrenceID, marshal.NewRefusalError(marshal.RefusalReceipt{
		Code: marshal.RefusalCodeParseInvalid, Message: "invalid proposal", Effects: marshal.EffectsNone,
	}, errors.New("invalid proposal")))
	w.Close()
	replacement := NewWorkspace(w.store, w.projectID, "SESSION-host-lease-replacement")
	replacement.workDir = w.runtime.ProjectRoot()
	replacement.AttachRuntime(w.runtime, w.projectIdentity)
	replacement.AttachExecutionHost(host)
	defer replacement.Close()
	if saved, ok := replacement.loadProposalRefusalReceipt(t.Context(), receipt.OccurrenceID); !ok || saved.Code != marshal.RefusalCodeParseInvalid {
		t.Fatalf("replacement client lost refusal receipt: %+v, found=%v", saved, ok)
	}
	if lease.revoked || w.proposalLaunchID() != before {
		t.Fatal("detach revoked the launch")
	}
	// The same durable receipt remains readable through the live broker after detach.
	out, err := proposalmcp.Call(context.Background(), cfg, "receipt", json.RawMessage(`{"submission_id":"detach-setting"}`))
	if err != nil {
		t.Fatalf("detached broker did not answer: %v", err)
	}
	var detached proposalMCPReceipt
	if err := json.Unmarshal(out, &detached); err != nil {
		t.Fatal(err)
	}
	if detached.OccurrenceID != receipt.OccurrenceID || detached.State != receipt.State {
		t.Fatalf("receipt changed: %+v", detached)
	}
	// Since v0.9.2 an unchanged or tightening setting applies at once; a
	// raise (rework limit 2 to 3) waits for the owner, so it stays pending.
	raw := `{"submission_id":"detached-new-setting","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`
	admitted := submitMCP(t, cfg, raw)
	if admitted.State != "admitted" || admitted.OccurrenceID == "" {
		t.Fatalf("detached submission was not admitted: %+v", admitted)
	}
	replayed := submitMCP(t, cfg, raw)
	if replayed.OccurrenceID != admitted.OccurrenceID || replayed.State != admitted.State {
		t.Fatalf("detached replay changed the journal: %+v", replayed)
	}
	if _, err := proposalmcp.Call(t.Context(), cfg, "submit", json.RawMessage(`{"submission_id":"detached-new-setting","proposal":{"action":"setting","key":"rework-limit","value":"4"}}`)); err == nil {
		t.Fatal("detached broker accepted a changed payload for the same submission")
	}
	pending := host.PendingPermissions()
	found := false
	for _, req := range pending {
		if req.SourceOccurrence == admitted.OccurrenceID && req.SourceLaunch == before {
			found = true
		}
	}
	if !found {
		t.Fatalf("detached submission lost its launch-bound permission: %+v", pending)
	}
	goalReceipt := submitMCP(t, cfg, `{"submission_id":"detached-goal","proposal":{"action":"goal","value":"Fix the calculator and document its tests","criteria":"[\"Calculator tests pass\"]"}}`)
	if goalReceipt.State != "applied" {
		t.Fatalf("detached Goal was not applied: %+v", goalReceipt)
	}
	goal, err := w.runtime.Store().GetActiveGoalContract(t.Context(), w.sessionID)
	if err != nil || !goal.Confirmation.Settled() || goal.DesiredOutcome != "Fix the calculator and document its tests" {
		t.Fatalf("detached Goal: %+v %v", goal, err)
	}
	w.proposalMCP.mu.Lock()
	liveErr := w.validateProposalLease(lease)
	w.proposalMCP.mu.Unlock()
	if liveErr != nil {
		t.Fatalf("detached lease is inactive: %v", liveErr)
	}
	if err := host.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !lease.revoked {
		t.Fatal("shutdown did not revoke the launch")
	}
	if _, err := proposalmcp.Call(context.Background(), cfg, "receipt", json.RawMessage(`{"submission_id":"absent"}`)); err == nil {
		t.Fatal("shutdown broker answered")
	}
}

func TestHostNativeLeaseSurvivesTUIDetach(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	_, _, dir, err = w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr.session.SessionID = "native-host-session"
	w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
	w.activateNativeProposalMCP(dir)
	lease := w.proposalMCP.active
	if lease == nil || !lease.native {
		t.Fatal("native lease not activated")
	}
	w.Close()
	tr.mu.Lock()
	closed := tr.closed
	tr.mu.Unlock()
	if closed || lease.revoked {
		t.Fatal("terminal detach stopped native launch")
	}
	w.proposalMCP.mu.Lock()
	err = w.validateProposalLease(lease)
	w.proposalMCP.mu.Unlock()
	if err != nil {
		t.Fatalf("detached native lease refused: %v", err)
	}
	out, submitErr := w.handleProposalMCP(context.Background(), lease, "memory_submit", json.RawMessage(`{"submission_id":"after-detach","title":"Project convention","body":"Keep the canonical journal."}`))
	if submitErr != nil {
		t.Fatalf("detached memory submission: %v", submitErr)
	}
	var receipt memoryMCPReceipt
	if err = json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	pending := host.PendingPermissions()
	if receipt.State != "pending_permission" || len(pending) != 1 || pending[0].Object != receipt.MemoryID {
		t.Fatalf("detached submission lost pending authority: %+v %+v", receipt, pending)
	}
	if err = host.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	closed = tr.closed
	tr.mu.Unlock()
	if !closed || !lease.revoked {
		t.Fatal("host shutdown retained native launch")
	}
}

func TestHostOwnerAnswerFromReplacementBoard(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	_, _, dir, err = w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr.session.SessionID = "native-answer-session"
	w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
	w.activateNativeProposalMCP(dir)
	lease := w.proposalMCP.active
	w.Close()
	// Submit after the original client has closed, then answer using a new
	// Board projection with no chat transport or proposal lease of its own.
	raw := json.RawMessage(`{"submission_id":"detached-question","proposal":{"action":"ask","question":"Which option?","choices":"[{\"key\":\"enter\",\"label\":\"Reviewed option\"},{\"key\":\"b\",\"label\":\"Other option\"}]"}}`)
	if _, err := w.handleProposalMCP(t.Context(), lease, "submit", raw); err != nil {
		t.Fatal(err)
	}
	replacement := NewWorkspace(w.store, w.projectID, w.sessionID)
	replacement.workDir = root
	replacement.AttachRuntime(w.runtime, w.projectIdentity)
	replacement.AttachExecutionHost(host)
	defer replacement.Close()
	card := replacement.currentAsk()
	if card == nil || card.Question != "Which option?" {
		t.Fatalf("replacement Board lost hosted question: %+v", card)
	}
	answer := askAnswerBinding{Project: card.Project, ID: card.ID, Launch: card.Launch, Revision: card.Revision, Actor: "owner:web", Key: "enter"}
	for i := range 2 {
		result := replacement.answerAskBound(t.Context(), answer)
		want := "answered"
		if i == 1 {
			want = "replayed"
		}
		if result.Err != nil || result.Status != want {
			t.Fatalf("Board answer: %+v", result)
		}
	}
	tr.mu.Lock()
	sent := append([]string(nil), tr.sent...)
	tr.mu.Unlock()
	if len(sent) != 1 || sent[0] != "Reviewed option" {
		t.Fatalf("answer delivery: %+v", sent)
	}
	if replacement.currentAsk() != nil {
		t.Fatal("answered question remained on the Board")
	}
	if _, err := w.handleProposalMCP(t.Context(), lease, "submit", raw); err != nil {
		t.Fatal(err)
	}
	if replacement.currentAsk() != nil {
		t.Fatal("broker replay reopened the answered question")
	}
}

func TestHostMCPApplicationSerializesRevocation(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-host-application", false)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	cfg := bindWorkspaceMCP(t, w)
	lease := w.proposalMCP.active
	submitMCP(t, cfg, `{"submission_id":"host-serial","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`)
	pending := w.permissions.queue.Take(false)
	if len(pending) != 1 {
		t.Fatalf("pending requests: %+v", pending)
	}
	req := pending[0]
	finish, err := w.beginProposalMCPApply(req)
	if err != nil {
		t.Fatal(err)
	}
	started, done := make(chan struct{}), make(chan struct{})
	go func() { close(started); w.revokeProposalLease(lease); close(done) }()
	<-started
	select {
	case <-done:
		t.Fatal("revocation crossed canonical application")
	default:
	}
	refusal := marshal.NewRefusalError(marshal.RefusalReceipt{Code: marshal.RefusalCodeStaleBinding, Message: "reviewed state changed", Effects: marshal.EffectsNone}, errors.New("changed"))
	if err = finish(true, refusal); err != nil {
		t.Fatal(err)
	}
	<-done
	if _, err = w.beginProposalMCPApply(req); err == nil {
		t.Fatal("application admitted after revocation")
	}
	receipt, ok := w.runtime.LoadProposalRefusalReceipt(t.Context(), req.SourceOccurrence)
	if !ok || receipt.Code != marshal.RefusalCodeStaleBinding {
		t.Fatalf("lost refusal journal: %+v %v", receipt, ok)
	}
}

func TestHostMCPDecisionBindingSurvivesDetach(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-host-decision", false)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	cfg := bindWorkspaceMCP(t, w)
	lease := w.proposalMCP.active
	req := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "session", Reason: "inspect", ApprovalBinding: "reviewed-binding"}
	w.permissions.build.pending = map[string]*buildPendingDecision{"question": {request: req, provider: lease.provider, launchID: lease.id, deadline: time.Now().Add(time.Minute)}}
	raw := `{"submission_id":"answer","proposal":{"action":"decide","id":"question","allow":false,"reason":"scope denied"}}`
	receipt := submitMCP(t, cfg, raw)
	if receipt.State != "answer_accepted" {
		t.Fatalf("answer lost its receipt: %+v", receipt)
	}
	pending, err := w.store.PendingMarshalProposals(t.Context(), w.projectID)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending journal: %+v %v", pending, err)
	}
	var bound permission.Request
	if err := json.Unmarshal([]byte(pending[0].RequestJSON), &bound); err != nil {
		t.Fatal(err)
	}
	req.SourceLaunch, req.SourceOccurrence = lease.id, receipt.OccurrenceID
	if bound != req {
		t.Fatalf("reviewed binding changed: %+v", bound)
	}
	w.Close()
	replay := submitMCP(t, cfg, raw)
	if replay.OccurrenceID != receipt.OccurrenceID || replay.State != receipt.State {
		t.Fatalf("detached answer replay changed: %+v", replay)
	}
	if lease.revoked {
		t.Fatal("detach revoked the decision lease")
	}
}

func TestHostProposalSuppressionSurvivesTUIDetach(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-host-suppression", false)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	rec := refusalSuppressionRecord{
		Key:   refusalSuppressionKey{RunID: "run", Target: "task", Op: "resume", BindingRevision: "1"},
		Count: 2, UpdatedAt: time.Now().UTC(),
	}
	marker := suppressionMarkerID(rec.Key)
	receipt := marshal.RefusalReceipt{Code: marshal.RefusalCodeStaleBinding, Message: "reviewed state changed", Effects: marshal.EffectsNone}
	m := w.marshalSession()
	m.refusalMu.Lock()
	err = w.saveRefusalSuppressionLocked(t.Context(), m, marker, rec, receipt, "refused")
	m.refusalMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	replacement := NewWorkspace(w.store, w.projectID, "SESSION-host-suppression-replacement")
	replacement.workDir = w.runtime.ProjectRoot()
	replacement.AttachRuntime(w.runtime, w.projectIdentity)
	replacement.AttachExecutionHost(host)
	defer replacement.Close()
	m = replacement.marshalSession()
	m.refusalMu.Lock()
	saved, ok, err := replacement.loadRefusalSuppressionLocked(t.Context(), m, marker)
	m.refusalMu.Unlock()
	if err != nil || !ok || saved.Count != 2 || saved.Key != rec.Key {
		t.Fatalf("detached journal changed: %+v, found=%v: %v", saved, ok, err)
	}
	if err := replacement.resetAutomaticRefusalSuppression("run", "task"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := w.runtime.LoadProposalSuppression(t.Context(), marker); err != nil || ok {
		t.Fatalf("replacement reset left durable marker: found=%v: %v", ok, err)
	}
	events, err := w.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		if event.Data["run_id"] == "run" && event.Data["target"] == "task" && event.Data["op"] == "resume" {
			found = true
		}
	}
	if !found {
		t.Fatal("detached journal lost refusal audit")
	}
}

func TestHostAskAnswerAfterTUIDetach(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	_, _, dir, err = w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr.session.SessionID = "retained-session"
	w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
	w.activateNativeProposalMCP(dir)
	lease := w.proposalMCP.active
	w.Close()
	// Drop the terminal receiver and ledger. The retained launch and the
	// bound owner action must use host state exclusively.
	w.chat.mu.Lock()
	w.chat.tr, w.chat.hostSend = nil, nil
	w.chat.mu.Unlock()
	w.permissions.mu.Lock()
	w.permissions.askLedger = nil
	w.permissions.mu.Unlock()
	out, err := w.handleProposalMCP(t.Context(), lease, "submit", json.RawMessage(`{"submission_id":"detached-question","proposal":{"action":"ask","question":"Which option?","choices":"[{\"key\":\"enter\",\"label\":\"Reviewed option\"},{\"key\":\"b\",\"label\":\"Other option\"}]"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var receipt proposalMCPReceipt
	if err := json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	card := w.currentAsk()
	if receipt.OccurrenceID == "" || card == nil {
		t.Fatalf("detached question lost: %s", out)
	}
	// Use the same bound owner action as the browser Board, with no terminal
	// subscriptions or workers alive to deliver the answer.
	binding := askAnswerBinding{Project: card.Project, ID: card.ID, Launch: card.Launch, Revision: card.Revision, Actor: "owner:web", Key: "enter"}
	result := w.answerAskBound(t.Context(), binding)
	if result.Err != nil || result.Status != "answered" {
		t.Fatalf("answer: %+v", result)
	}
	turns := tr.sentTurns()
	if len(turns) != 1 || turns[0] != "Reviewed option" {
		t.Fatalf("receiver got: %v", turns)
	}
	replay := w.answerAskBound(t.Context(), binding)
	if replay.Err != nil || replay.Status != "replayed" || len(tr.sentTurns()) != 1 {
		t.Fatalf("answer replay: %+v", replay)
	}
	binding.Key = "b"
	if changed := w.answerAskBound(t.Context(), binding); changed.Err == nil {
		t.Fatal("answered card accepted a different choice")
	}
}

func TestHostPermissionPromptAfterTUIDetach(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	_, _, dir, err = w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr.session.SessionID = "retained-permission-session"
	w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
	w.activateNativeProposalMCP(dir)
	w.Close()
	// The terminal projection need not retain the transport. The host owns it.
	w.chat.mu.Lock()
	w.chat.tr = nil
	w.chat.mu.Unlock()
	tr.mu.Lock()
	tr.decided["detached-call"] = chattransport.Decision{Allow: true}
	tr.mu.Unlock()
	raw := json.RawMessage(`{"tool_name":"Read","input":{"path":"/reviewed"},"tool_use_id":"detached-call"}`)
	out, err := w.answerChatPermission(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Behavior string `json:"behavior"`
	}
	if err := json.Unmarshal(out, &result); err != nil || result.Behavior != "allow" {
		t.Fatalf("detached permission answer: %s %v", out, err)
	}
	if err := host.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := w.answerChatPermission(t.Context(), raw); err == nil {
		t.Fatal("shutdown retained prompt authority")
	}
}
