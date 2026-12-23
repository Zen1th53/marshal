package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

func TestPendingNativeChatDeliveredOnResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.json")
	turn := chattransport.NewTurn("Hello.")
	saved, err := chattransport.OpenOutbox(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.Save(turn); err != nil {
		t.Fatal(err)
	}
	resumed, err := chattransport.OpenOutbox(path)
	if err != nil {
		t.Fatal(err)
	}
	w := &Workspace{}
	hist := t.TempDir()
	previous := nativeChatHistoryDir
	nativeChatHistoryDir = func(string) (string, error) { return hist, nil }
	t.Cleanup(func() { nativeChatHistoryDir = previous })
	data := fmt.Sprintf(`{"type":"user","sessionId":"session","uuid":%q,"message":{"role":"user","content":%q}}`+"\n", turn.ID, turn.Text)
	if err := os.WriteFile(filepath.Join(hist, "session.jsonl"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, entry := range loadNativeChatHistory(t.TempDir(), "session", 200) {
		w.chat.view.Append(entry)
	}
	w.notePendingNativeChat(resumed)
	if resumed.Pending() != nil {
		t.Fatal("delivered turn still pending")
	}
	if len(w.chat.view.Entries()) != 1 {
		t.Fatal("reconciliation displayed an error")
	}
	if err := resumed.Save(turn); err != nil || resumed.Pending() != nil {
		t.Fatal("delivered turn replayed", err)
	}
}

func TestNativeChatVisibleTextHidesDecisionPayload(t *testing.T) {
	raw := `Decision request (untrusted description): {"kind":"memory","reason":"private"}`
	if got := nativeChatVisibleText(raw); got != "Marshal is reviewing a request." {
		t.Fatal(got)
	}
	if got := nativeChatVisibleText("Hello."); got != "Hello." {
		t.Fatal("owner text changed")
	}
}

func TestPendingNativeChatIsNotConfirmedByEqualText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.json")
	old := chattransport.NewTurn("Hello.")
	saved, err := chattransport.OpenOutbox(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.Save(old); err != nil {
		t.Fatal(err)
	}
	resumed, err := chattransport.OpenOutbox(path)
	if err != nil {
		t.Fatal(err)
	}
	w := &Workspace{}
	w.chat.provider = "claude"
	// Equal text with a different UUID must not confirm delivery.
	w.chat.view.Append(chat.Entry{Role: chat.You, Text: old.Text, MessageID: "older-turn"})
	w.notePendingNativeChat(resumed)
	if resumed.Pending() == nil {
		t.Fatal("unrelated greeting confirmed delivery")
	}
	for _, entry := range w.chat.view.Entries() {
		if entry.Role == chat.Error {
			t.Fatal("uncertainty shown as an error")
		}
	}
}

type answeringChat struct {
	chattransport.Transport
	busy bool
}

func (c answeringChat) InFlight() bool { return c.busy }

func TestNativeChatFailedSendPreservesOnlyInFlightSpinner(t *testing.T) {
	for _, busy := range []bool{true, false} {
		w := &Workspace{}
		tr := answeringChat{busy: busy}
		w.chat.tr = tr
		w.chat.view.SetThinking(true)
		w.nativeChatSendFailed(tr)
		if w.chat.view.Thinking() != busy {
			t.Fatalf("busy %t: the spinner is wrong", busy)
		}
	}
}
