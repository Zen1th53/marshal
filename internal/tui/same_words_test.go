//go:build linux

package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// This window's message and one of another terminal with the same words are two
// messages, whichever turn begins first.
func TestSameWordsHereAndElsewhere(t *testing.T) {
	for _, otherFirst := range []bool{false, true} {
		w, _ := realControlWorkspace(t, "SESSION-same-words-here", false)
		w.screen = NewScreen(nil)
		hostedFake(t, w)
		if err := saveChatBinding(w.providerRoot(), chatBinding{Provider: "codex", Conversation: "chat-1"}); err != nil {
			t.Fatal(err)
		}
		host := &attachedHost{hub: control.NewHub("epoch", 16)}
		host.add(control.JournalRecord{Turn: "one", State: "running", Text: "begin"}, control.JournalRecord{Turn: "one", Kind: "text", Message: "m1", Text: "ready"},
			control.JournalRecord{Turn: "one", Kind: "result"})
		w.AttachExecutionClient(host)
		chatWaitFor(t, "the conversation", func() bool { return len(chatRoles(w, "ready")) == 1 })

		w.chat.mu.Lock()
		w.chat.view.Append(chat.Entry{Role: chat.You, At: time.Now(), Text: "go on"})
		view := w.chat.tr.(*clientChat)
		w.chat.mu.Unlock()
		_ = w.sendFromClient(t.Context(), view, chattransport.Turn{ID: "here", Text: "go on", Owner: true})
		turns := []control.Ref{"here", "elsewhere"}
		if otherFirst {
			turns = []control.Ref{"elsewhere", "here"}
		}
		for _, turn := range turns {
			host.add(control.JournalRecord{Turn: turn, State: "running", Text: "go on"},
				control.JournalRecord{Turn: turn, Kind: "text", Message: turn, Text: "answer for " + control.Text(turn)},
				control.JournalRecord{Turn: turn, Kind: "result"})
		}
		chatWaitFor(t, "both answers", func() bool { return len(chatRoles(w, "answer for ")) == 2 })
		if n := len(chatRoles(w, "go on")); n != 2 {
			t.Errorf("the other first %t: two messages are on the screen %d times", otherFirst, n)
		}
	}
}
