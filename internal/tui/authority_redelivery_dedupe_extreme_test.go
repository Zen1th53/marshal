//go:build linux && !governed

package tui

import (
	"context"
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
	w := startupCodexDecisionWorkspace(t)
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

	// A different Marshal launch never saw it: it gets the whole request.
	w.permissions.mu.Lock()
	delete(w.permissions.build.pending, "decision-first")
	r := w.permissions.build.redeliver[req.Key()]
	r.launch, r.next = "an-earlier-launch", time.Now().Add(-time.Second)
	w.permissions.mu.Unlock()
	w.routeBuildPermission(ctx, req)
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	for id, p := range w.permissions.build.pending {
		if id == "decision-first" || !strings.HasPrefix(p.text, "Decision request (untrusted description):") {
			t.Fatalf("a new launch got %s %q, want the whole request under a new id", id, p.text)
		}
	}
}
