//go:build linux && !governed

package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/permission"
)

func TestDecisionJSONEscapesEveryTerminalControlWithoutChangingData(t *testing.T) {
	reason := "\n\x1b\x7f\u0085\u202e\U000e0001"
	data, _ := json.Marshal(map[string]string{"reason": reason})
	safe := terminalSafeDecisionJSON(data)
	if strings.ContainsAny(safe, reason) {
		t.Fatal("terminal control remained literal")
	}
	var decoded map[string]string
	if err := json.Unmarshal([]byte(safe), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["reason"] != reason {
		t.Fatal("escaping changed decision description data")
	}
}

// The whole request reaches the chat, however long, with every control
// character still escaped.
func TestDecisionMessageIsWholeAndEscaped(t *testing.T) {
	marshalDecidesReads(t)
	w := startupCodexDecisionWorkspace(t)
	req := permission.Request{Kind: "read", Object: t.TempDir(), Reason: strings.Repeat("long request ", 180) + "\ncontrol \x1b\x7f\u0085\u202e\U000e0001"}
	if !w.routeBuildPermission(t.Context(), req) {
		t.Fatal("not routed")
	}
	_, p := pendingCodexDecision(t, w)
	sent := openedChat(t, w).texts()
	if len(sent) != 1 || sent[0] != p.text || strings.Count(sent[0], "long request ") != 180 {
		t.Fatalf("not the whole request: %q", sent)
	}
	if strings.ContainsAny(sent[0], "\n\x1b\x7f\u0085\u202e\U000e0001") || !strings.Contains(sent[0], `\n`) {
		t.Fatal("a control character reached the chat")
	}
}

// A request that got no chat to go to expires on record. It is asked again
// later, never granted or denied by time.
func TestUndeliveredQuestionExpiryIsAuditedAndNeverSent(t *testing.T) {
	marshalDecidesReads(t)
	w := startupCodexDecisionWorkspace(t)
	chat := openedChat(t, w)
	w.noteNativeTurn("owner-turn", true, "Explain the plan")
	req := permission.Request{Kind: "read", Object: t.TempDir()}
	w.routeBuildPermission(t.Context(), req)
	_, p := pendingCodexDecision(t, w)
	w.stopNativeChat()
	w.permissions.mu.Lock()
	p.deadline = time.Now().Add(-time.Second)
	w.permissions.mu.Unlock()
	w.routeBuildPermission(t.Context(), req)
	if sent := chat.texts(); len(sent) != 0 {
		t.Fatalf("an expired question was sent: %q", sent)
	}
	w.permissions.mu.Lock()
	pending := len(w.permissions.build.pending)
	w.permissions.mu.Unlock()
	if pending != 0 {
		t.Fatal("expired request retained")
	}
	events, err := w.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" && event.Data["object"] == req.Object {
			t.Fatalf("unanswered question decided: %+v", event.Data)
		}
		if event.Type == "PERMISSION_REDELIVERY_SCHEDULED" && event.Data["object"] == req.Object {
			found = true
		}
	}
	if !found {
		t.Fatal("expiry re-delivery not durable")
	}
}

// The Marshal works on one question at a time: the second waits, keeps its ID
// and time, and is sent when the turn with the first has ended.
func TestSecondQuestionWaitsForTheFirstTurn(t *testing.T) {
	marshalDecidesReads(t)
	w := startupCodexDecisionWorkspace(t)
	chat := openedChat(t, w)
	first := permission.Request{Kind: "read", Object: t.TempDir()}
	second := permission.Request{Kind: "read", Object: t.TempDir()}
	w.routeBuildPermission(t.Context(), first)
	firstID, firstPending := pendingCodexDecision(t, w)
	w.routeBuildPermission(t.Context(), second)
	w.permissions.mu.Lock()
	var secondID string
	var secondPending *buildPendingDecision
	for id, p := range w.permissions.build.pending {
		if p.request == second {
			secondID, secondPending = id, p
		}
	}
	w.permissions.mu.Unlock()
	if secondPending == nil {
		t.Fatal("second question missing")
	}
	deadline := secondPending.deadline
	for range 4 {
		w.routeBuildPermission(t.Context(), second)
	}
	w.permissions.mu.Lock()
	same := w.permissions.build.pending[firstID] == firstPending && w.permissions.build.pending[secondID] == secondPending && secondPending.deadline.Equal(deadline) && !secondPending.delivered
	w.permissions.mu.Unlock()
	if !same || len(chat.texts()) != 1 {
		t.Fatalf("the second question did not wait: %q", chat.texts())
	}
	endChatTurn(w)
	w.routeBuildPermission(t.Context(), second)
	if sent := chat.texts(); len(sent) != 2 || !strings.Contains(sent[1], secondID) {
		t.Fatalf("the second question was not sent next: %q", sent)
	}
	if explicitReadGrant(w.runtime, first.Object) || explicitReadGrant(w.runtime, second.Object) {
		t.Fatal("question delivery granted authority")
	}
}
