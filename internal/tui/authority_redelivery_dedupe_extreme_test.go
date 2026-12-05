//go:build linux && !governed

package tui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/permission"
)

// Workstation: the same decision request was typed into the Marshal chat
// 6-7 times, each a new id with the whole raw request. A re-delivery to the
// same Marshal launch keeps the id it already has and sends a one-line
// reminder: no second copy of the request, no second request record.
func TestRedeliveryToTheSameChatIsAReminderNotACopy(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-redelivery-reminder", false)
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": {paneID: "%42", provider: "codex"}}
	cfg := bindWorkspaceMCP(t, w)
	launch := w.proposalLaunchID()
	if launch == "" {
		t.Fatal("fixture has no live Marshal launch")
	}
	// Delivery is deferred, so the test reads what would be typed.
	ctx := context.WithValue(t.Context(), privateDecisionRegistrationKey{}, true)
	req := permission.Request{ProposalID: "worker-setting", Kind: "marshal-command", Object: "/marshal settings control strict", Who: "worker-1", Reason: "Apply the exact proposed setting"}
	first := &buildPendingDecision{request: req, provider: "codex", paneID: "%42", launchID: launch, deadline: time.Now().Add(-time.Second), delivered: true, text: "Decision request (untrusted description): {}"}
	w.permissions.build.pending = map[string]*buildPendingDecision{"decision-first": first}
	if !w.routeBuildPermission(ctx, req) {
		t.Fatal("not handled")
	}
	if len(w.permissions.build.pending) != 0 {
		t.Fatal("the unanswered copy is still pending")
	}
	w.permissions.queue.Take(false)
	w.permissions.mu.Lock()
	w.permissions.build.redeliver[req.Key()].next = time.Now().Add(-time.Second)
	w.permissions.mu.Unlock()
	if !w.routeBuildPermission(ctx, req) {
		t.Fatal("re-delivery not handled")
	}
	w.permissions.mu.Lock()
	again, ok := w.permissions.build.pending["decision-first"]
	n := len(w.permissions.build.pending)
	w.permissions.mu.Unlock()
	if !ok || n != 1 {
		t.Fatalf("the re-delivery did not keep the delivered id: %d pending", n)
	}
	if !strings.HasPrefix(again.text, decisionReminderPrefix+"decision-first ") || strings.Contains(again.text, "untrusted description") || strings.Contains(again.text, req.Object) {
		t.Fatalf("re-delivery text %q, want a reminder without the request", again.text)
	}
	events, err := w.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Type == "PERMISSION_REQUESTED" && e.Data["object"] == req.Object {
			t.Fatalf("a second request record for the same copy: %+v", e.Data)
		}
	}
	t.Run("new launch", func(t *testing.T) {
		w2 := startupCodexDecisionWorkspace(t)
		w2.permissions.build.redeliver = map[string]*extremeRedelivery{req.Key(): {attempts: 1, id: "decision-first", launch: "an-earlier-launch", next: time.Now().Add(-time.Second)}}
		testRedeliveryToANewLaunch(t, w2, ctx, req)
	})

	// The reminder is answerable: the Marshal's answer under the id it
	// already has is taken and applied, so a reminder is never a dead end.
	payload, _ := json.Marshal(map[string]any{"submission_id": "answer-reminder", "proposal": map[string]any{"action": "decide", "id": "decision-first", "allow": false, "reason": "not this setting"}})
	if receipt := submitMCP(t, cfg, string(payload)); receipt.State != "answer_accepted" {
		t.Fatalf("the answer to the reminded id was refused: %+v", receipt)
	}
	batch := w.permissions.queue.Take(false)
	if len(batch) != 1 || !w.routeBuildPermission(ctx, batch[0]) {
		t.Fatalf("the answer was not applied: %+v", batch)
	}
	events, err = w.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	decided := false
	for _, e := range events {
		if e.Type == "PERMISSION_DECIDED" && e.Data["object"] == req.Object {
			decided = true
		}
	}
	if !decided {
		t.Fatal("the reminded decision was never decided")
	}
}

// The last re-delivery carries the whole request again under the same id:
// by then the chat may have compacted the copy a reminder points at.
func TestLastRedeliveryRepeatsTheWholeRequest(t *testing.T) {
	w := startupCodexDecisionWorkspace(t)
	launch := w.proposalLaunchID()
	ctx := context.WithValue(t.Context(), privateDecisionRegistrationKey{}, true)
	req := permission.Request{ProposalID: "worker-setting", Kind: "marshal-command", Object: "/marshal settings control strict", Who: "worker-1", Reason: "Apply the exact proposed setting"}
	w.permissions.build.redeliver = map[string]*extremeRedelivery{req.Key(): {attempts: extremeDecisionRedeliveries, id: "decision-last", launch: launch, next: time.Now().Add(-time.Second)}}
	if !w.routeBuildPermission(ctx, req) {
		t.Fatal("not handled")
	}
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	p := w.permissions.build.pending["decision-last"]
	if p == nil || !strings.HasPrefix(p.text, "Decision request (untrusted description):") {
		t.Fatalf("the last re-delivery is not the whole request under its id: %+v", w.permissions.build.pending)
	}
}

func testRedeliveryToANewLaunch(t *testing.T, w *Workspace, ctx context.Context, req permission.Request) {
	t.Helper()
	// A different Marshal launch never saw it: it gets the whole request.
	w.routeBuildPermission(ctx, req)
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	for id, p := range w.permissions.build.pending {
		if id == "decision-first" || !strings.HasPrefix(p.text, "Decision request (untrusted description):") {
			t.Fatalf("a new launch got %s %q, want the whole request under a new id", id, p.text)
		}
	}
}
