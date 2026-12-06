//go:build linux && !governed

package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/permission"
)

// A re-delivered decision is a one-line reminder; the owner's chat view
// shows neither it nor the request it points to.
func TestDecisionReminderIsHiddenFromTheOwnersChat(t *testing.T) {
	for _, text := range []string{decisionReminderText("decision-abc"), "Decision request (untrusted description): {}"} {
		if got := nativeChatVisibleText(text); got != "Marshal is reviewing a request." {
			t.Fatalf("%q shows as %q", text, got)
		}
	}
	if got := nativeChatVisibleText("Reminder: buy milk"); got != "Reminder: buy milk" {
		t.Fatalf("an ordinary line was hidden: %q", got)
	}
}

// Trial: a request the Marshal refused was written to its inbox as the
// owner's "operator popup decision: declined" though the owner declined
// nothing. Only the owner's own decline says "declined".
func TestMarshalRefusalIsNotRecordedAsTheOwnersDecline(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-decline-notice", false)
	req := permission.Request{Kind: "marshal-command", Object: "/marshal settings control strict", Who: "Marshal", ProposalID: "setting"}
	w.marshalProposalDecisionNotice(req, false, nil, "marshal")
	raw, _ := os.ReadFile(inboxPath(rt.ProjectRoot(), "marshal"))
	if strings.Contains(string(raw), "declined") || strings.Contains(string(raw), "operator popup decision") || !strings.Contains(string(raw), "not an owner decision") {
		t.Fatalf("the Marshal's refusal reads as the owner's: %s", raw)
	}
	w.marshalProposalDecisionNotice(req, false, nil, "owner")
	raw, _ = os.ReadFile(inboxPath(rt.ProjectRoot(), "marshal"))
	if !strings.Contains(string(raw), "operator popup decision\n\ndeclined: /marshal settings control strict") {
		t.Fatalf("the owner's decline is missing: %s", raw)
	}
}
