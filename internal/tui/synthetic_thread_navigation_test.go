//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

type syntheticThreadHost struct{ *journalHost }

func (h syntheticThreadHost) SessionOperation(ctx context.Context, cmd control.SessionCommand) (control.SessionReply, error) {
	if read, ok := cmd.Operation.(control.ReadOutput); ok && read.Record == 2 && cmd.Session == "chat-1" {
		return control.SessionReply{Output: &control.CallOutput{Text: "synthetic output hidden-value-4821"}}, nil
	}
	return h.journalHost.SessionOperation(ctx, cmd)
}

func TestConsoleThreadFindAndOpenCall(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "synthetic-thread")
	t.Cleanup(w.Close)
	h := syntheticThreadHost{&journalHost{hub: control.NewHub("one", 32), epoch: "one"}}
	start := time.Now()
	h.add(control.JournalRecord{Turn: "m", State: "running", Text: "inspect", At: start},
		control.JournalRecord{Turn: "m", Kind: "tool_use", Tool: "shell", Call: "call", At: start, JournalNote: control.JournalNote{Detail: "list files"}},
		control.JournalRecord{Turn: "m", Kind: "tool_result", Call: "call", At: start.Add(time.Second), JournalNote: control.JournalNote{HasOutput: true}},
		control.JournalRecord{Turn: "m", Kind: "text", Message: "answer", Text: "file listing hidden-value-4821"},
		control.JournalRecord{Turn: "m", Kind: "result", At: start.Add(time.Second), JournalNote: control.JournalNote{Engine: "codex"}})
	w.executionClient = h
	w.mu.Lock()
	w.state.KnownSecrets = []string{"hidden-value-4821"}
	w.mu.Unlock()
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	w.focusNativeChat(true)
	c := w.newConsoleThread()
	defer c.dispose()
	consoleThreadWait(t, c, "thread", 80, 24, func(s string) bool { return strings.Contains(s, "file listing") })
	c.key(t.Context(), KeyEvent{Type: KeyCtrlF})
	consoleThreadType(t, c, "list files")
	if c.nav.total != 1 || w.consoleThreadDraft() != "" {
		t.Fatal("find did not stay in the thread")
	}
	c.key(t.Context(), KeyEvent{Type: KeyCtrlD})
	screen := consoleThreadWait(t, c, "opened call", 80, 24, func(s string) bool { return strings.Contains(s, "synthetic output") })
	text, count := c.layout.ConversationText()
	if count != 1 || !strings.Contains(text, "file listing") || strings.Contains(text, "synthetic output") || strings.Contains(screen+text, "hidden-value-4821") {
		t.Fatal("unexpected conversation copy or unmasked text")
	}
}

func TestConsoleThreadFindFromBoardType(t *testing.T) {
	w := mountThreadChat(t, newFakeChatTransport())
	w.mu.Lock()
	w.boardSettings.chooseWorkMode = false
	w.boardSettings.workMode = "manual"
	w.mu.Unlock()
	w.consoleThreadCurrent().ownerTurn(chattransport.Turn{ID: "m", Owner: true, Text: "inspect files"})
	w.focusNativeChat(false)
	w.openSay()
	if !strings.Contains(mountedThreadFrame(w), "inspect files") {
		t.Fatal("missing transcript above Board input")
	}
	for _, r := range "\x06files" {
		if !w.boardThreadFindKey(ParseKey([]byte(string(r)))) {
			t.Fatalf("Find missed %q", r)
		}
	}
	if !strings.Contains(mountedThreadFrame(w), "Find 1/1") || w.composer.Text() != "" || w.nativeChatFocused() {
		t.Fatal("Find did not keep the query in the thread and focus on the Board")
	}
}
