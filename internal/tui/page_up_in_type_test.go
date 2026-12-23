//go:build linux

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// In TYPE Page Up scrolls the conversation and loads what came before, also
// when the Board's own prompt has the keyboard and not the chat's.
func TestPageUpInTypeScrollsTheConversation(t *testing.T) {
	for name, chat := range map[string]bool{"chat prompt": true, "Board prompt": false} {
		t.Run(name, func(t *testing.T) {
			w, _ := receiptTestWorkspace(t, "page-up")
			t.Cleanup(w.Close)
			h := &journalHost{hub: control.NewHub("one", 32), epoch: "one"}
			h.add(control.JournalRecord{Kind: "session"})
			for n := range 40 {
				h.turn(n)
			}
			w.executionClient = h
			w.screen = NewScreen(nil)
			w.mu.Lock()
			// The first-start question would own the keys.
			w.boardSettings.chooseWorkMode, w.boardSettings.workMode = false, "manual"
			w.homeBoard, w.state.Marshal = true, &MarshalPanel{RunID: "run"}
			w.mu.Unlock()
			w.chat.mu.Lock()
			w.chat.tr = journalChat{newFakeChatTransport()}
			w.chat.mu.Unlock()
			if _, err := w.handleCommand(t.Context(), "/view console"); err != nil {
				t.Fatal(err)
			}
			chatWaitFor(t, "the last message", func() bool { return strings.Contains(mountedThreadFrame(w), "question 39") })
			w.focusNativeChat(chat)
			c := w.mountedConsole()
			if !chat {
				w.composer.SetText("half a thought")
			}
			w.handleTerminalKey(t.Context(), ParseKey([]byte("\x1b[5~")))
			if c.thread.scroll == (console.ThreadScroll{}) {
				t.Errorf("Page Up did not scroll the conversation; the activity offset is %d", w.scrollOffset)
			}
			if !chat && w.composer.Text() != "half a thought" {
				t.Errorf("the draft became %q", w.composer.Text())
			}
		})
	}
}
