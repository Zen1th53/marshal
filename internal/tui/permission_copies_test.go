//go:build linux

package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/permission"
)

func hostedPermissions(t *testing.T, w *Workspace) []control.PermissionRequest {
	t.Helper()
	reply, err := w.conversationOperation(t.Context(), "", "", control.ListPermissions{})
	if err != nil || reply.Permissions == nil {
		t.Fatalf("the list: %+v, %v", reply, err)
	}
	return reply.Permissions.Requests
}

// The provider asks twice for the same command. Each question has one card of
// its own, whatever its ID looks like, and an answer takes away only its card.
func TestSameCommandAskedTwiceHasTwoCards(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-same-command", false)
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	fake := hostedFake(t, w)
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	ids := []string{"ask-short", "ask-1-" + strings.Repeat("long", 20), "ask-2-" + strings.Repeat("long", 20)}
	for _, id := range ids {
		fake.perms <- chattransport.PermissionAsk{ID: id, Provider: "codex", ToolName: "Bash", Input: json.RawMessage(`{"command":"make check"}`), Summary: "make check"}
	}
	var asked []permission.Request
	chatWaitFor(t, "the questions", func() bool {
		w.permissions.mu.Lock()
		asked = append([]permission.Request(nil), w.permissions.inbox...)
		w.permissions.mu.Unlock()
		return len(asked) == len(ids)
	})
	open := map[string]bool{}
	for _, req := range asked {
		id := w.hostedPermissionDecision(req)
		if id == "" || open[id] {
			t.Fatalf("%q belongs to decision %q, seen before: %v", req.ApprovalBinding, id, open[id])
		}
		open[id] = true
	}
	w.refreshInboxApprovals(t.Context())
	if got := hostedPermissions(t, w); len(got) != len(ids) {
		t.Fatalf("%d cards for %d questions", len(got), len(ids))
	}

	answered := w.hostedPermissionDecision(asked[1])
	if err := w.answerNativeChatAsk(t.Context(), asked[1], true, "test"); err != nil {
		t.Fatal(err)
	}
	if got := w.hostedPermissionDecision(asked[1]); got != "" {
		t.Errorf("the answered question still belongs to %q", got)
	}
	chatWaitFor(t, "the answered card to go", func() bool {
		for _, r := range hostedPermissions(t, w) {
			if string(r.ID) == answered {
				return false
			}
		}
		return true
	})
	for _, req := range []permission.Request{asked[0], asked[2]} {
		if id := w.hostedPermissionDecision(req); id == "" || id == answered {
			t.Errorf("%q belongs to %q after the answer to another", req.ApprovalBinding, id)
		}
	}
}

// The card on the screen showed another request than the one that waits now. The
// answer is refused, and the waiting request keeps its card.
func TestAnswerToAChangedCardLeavesTheRequestOpen(t *testing.T) {
	chatSide, other, host, tr := twoSurfaces(t)
	sharedAsk(t, chatSide, other, "ask-1", "git status --short")
	waiting, answer := chatSide.boardInbox()[0].Request, inboxAnswer(t, chatSide, 'a')
	painted := waiting
	painted.Reason = "what the card said before"
	if err := chatSide.decideBoundInbox(t.Context(), answer, &painted); err == nil || !strings.Contains(err.Error(), "no longer pending") {
		t.Fatalf("the answer to the old card: %v", err)
	}
	if tr.count != 0 || len(host.PendingPermissions()) != 1 || len(chatSide.boardInbox()) != 1 || chatPermissionRecords(t, chatSide) != 0 {
		t.Fatalf("answers %d, waiting %d", tr.count, len(host.PendingPermissions()))
	}
	if err := chatSide.decideBoundInbox(t.Context(), answer, &waiting); err != nil || tr.count != 1 {
		t.Fatalf("the answer to the card in view: %v, answers %d", err, tr.count)
	}
}
