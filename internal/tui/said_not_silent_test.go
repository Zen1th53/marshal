//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// Without a run /status still names the decision that waits for the owner.
func TestStatusWithoutARunNamesWhatWaits(t *testing.T) {
	w, _ := waitingConsole(t, true)
	status := func() string {
		out, err := w.ExecuteCommand(t.Context(), "/status")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := status(); strings.Contains(out, "Waiting for you") {
		t.Fatalf("nothing waits yet:\n%s", out)
	}
	p, err := parseMarshalProposal(`MARSHAL_PROPOSAL {"action":"setting","key":"rework-limit","value":"3"}`)
	if err != nil {
		t.Fatal(err)
	}
	w.startPermissionQueue()
	w.enqueueValidatedMarshalProposal(p)
	chatWaitFor(t, "the owner's card", func() bool { return len(w.boardInbox()) == 1 })
	if out := status(); !strings.Contains(out, noRunLine) || !strings.Contains(out, "Waiting for you: 1") || !strings.Contains(out, "rework-limit") {
		t.Fatalf("the waiting decision is not in /status:\n%s", out)
	}
}

type nextConversation struct{ journalChat }

func (nextConversation) ConversationID() string { return "chat-2" }

// A picture does not go along into another conversation, and the chat says so
// once.
func TestPictureLeftBehindIsNamed(t *testing.T) {
	yes := true
	w, _, _ := offeredComposer(t, control.SessionFacts{Provider: "claude", CLIVersion: "9.8.7", Can: control.Abilities{Pictures: &yes}})
	composerText(w)
	picture := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(picture, []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	composerPress(t, w, KeyEvent{Type: KeyPaste, Paste: picture})
	w.chat.mu.Lock()
	w.chat.tr = nextConversation{w.chat.tr.(journalChat)}
	w.chat.mu.Unlock()
	composerText(w)
	composerText(w)
	if seen := composerChatText(w); strings.Count(seen, "Not attached here: a.png") != 1 {
		t.Fatalf("the picture is gone without a word:\n%s", seen)
	}
}
