package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

func TestPendingNativeChatDeliveredOnResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.json")
	turn := chattransport.NewTurn("Hello.")
	saved, err := chattransport.Persisted(nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.Prepare(turn); err != nil {
		t.Fatal(err)
	}
	saved.Close()
	resumed, err := chattransport.Persisted(nil, path)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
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
	if err := resumed.Prepare(turn); err != nil || resumed.Pending() != nil {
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

func TestPendingNativeChatAbandonmentIsNeutralAndRecorded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.json")
	old := chattransport.NewTurn("Hello.")
	saved, err := chattransport.Persisted(nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.Prepare(old); err != nil {
		t.Fatal(err)
	}
	saved.Close()
	resumed, err := chattransport.Persisted(nil, path)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	w := &Workspace{}
	w.chat.provider = "claude"
	// Equal text with a different UUID must not confirm delivery.
	w.chat.view.Append(chat.Entry{Role: chat.You, Text: old.Text, MessageID: "older-turn"})
	w.notePendingNativeChat(resumed)
	if resumed.Pending() == nil {
		t.Fatal("unrelated greeting confirmed delivery")
	}
	fresh := chattransport.NewTurn("hu")
	if err := resumed.Prepare(fresh); err != nil {
		t.Fatal(err)
	}
	if err := resumed.Prepare(fresh); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range w.chat.view.Entries() {
		if entry.Role == chat.Error {
			t.Fatal("uncertainty shown as an error")
		}
		if strings.Contains(entry.Text, "it was not resent") {
			count++
		}
	}
	if count != 1 || !strings.Contains(w.state.LastOutput, "Abandoned pending chat message "+old.ID) {
		t.Fatal("missing or repeated abandonment notice/activity")
	}
}

func TestNativeChatFailedSendPreservesOnlyInFlightSpinner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.json")
	saved, err := chattransport.Persisted(nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.Prepare(chattransport.NewTurn("Hello.")); err != nil {
		t.Fatal(err)
	}
	w := &Workspace{}
	w.chat.tr = saved
	w.chat.view.SetThinking(true)
	w.nativeChatSendFailed(saved)
	if !w.chat.view.Thinking() {
		t.Fatal("active turn lost spinner")
	}
	saved.Close()
	resumed, err := chattransport.Persisted(nil, path)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	w.chat.tr = resumed
	w.nativeChatSendFailed(resumed)
	if w.chat.view.Thinking() {
		t.Fatal("uncertain idle turn kept spinner")
	}
}
