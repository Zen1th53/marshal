//go:build linux

package tui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// cutHost is a host that removed the first records of its conversation.
type cutHost struct {
	*journalHost
	through uint64
}

func (h *cutHost) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	op, ok := c.Operation.(control.ReadJournal)
	h.mu.Lock()
	through := h.through
	h.mu.Unlock()
	if !ok || through == 0 {
		return h.journalHost.SessionOperation(ctx, c)
	}
	lost := op.Before == 0 && op.After.HostEpoch == "one" && op.After.Seq < through
	if op.Before == 0 {
		op.After.Seq = max(op.After.Seq, through)
		if op.After.HostEpoch != "one" {
			op.After = control.JournalCursor{HostEpoch: "one", Seq: through}
		}
	}
	c.Operation = op
	reply, err := h.journalHost.SessionOperation(ctx, c)
	if err != nil {
		return reply, err
	}
	page := reply.Journal
	page.CutThrough = through
	page.Records = slices.DeleteFunc(page.Records, func(r control.JournalRecord) bool { return r.Seq <= through })
	page.CutHere = op.Before != 0 && (len(page.Records) == 0 || page.Records[0].Seq == through+1)
	if lost {
		page.Reset = control.JournalResetCut
	}
	return reply, nil
}

// cut removes the first records while windows show them.
func (h *cutHost) cut(through uint64) {
	h.mu.Lock()
	h.through = through
	h.mu.Unlock()
	h.hub.Publish("chat-1", 0)
}

// A conversation is shown on the terminal and on the Web while its beginning is
// removed: what is left stays, what is said next follows, and at the top both
// say that it was cut.
func TestShownConversationIsCut(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "shown-cut")
	t.Cleanup(w.Close)
	h := &cutHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}}
	const turns, removed = 40, 10
	for n := range turns {
		h.turn(n)
	}
	w.executionClient = h
	w.boardSettings.workMode = "manual"
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.homeBoard, w.state.Marshal = true, &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	page := openWebThreadPage(t, w)
	if _, err := w.handleCommand(t.Context(), "/view console"); err != nil {
		t.Fatal(err)
	}
	w.focusNativeChat(true)
	c := w.homeThread()
	last := func(answer string) {
		t.Helper()
		chatWaitFor(t, answer+" on both", func() bool {
			_, web := page.connect()
			if web == nil || web.Resync || len(web.Turns) == 0 || !strings.Contains(consoleThreadText(c, 80, 40), answer) {
				return false
			}
			blocks := web.Turns[len(web.Turns)-1].Blocks
			return len(blocks) > 0 && blocks[len(blocks)-1].Text == answer
		})
	}
	last("answer 39")
	h.cut(3 * removed)
	h.turn(turns)
	last("answer 40")

	_, thread := page.connect()
	shown, cut := thread.Turns, false
	for range turns {
		reply := page.conversation(map[string]any{"conversation": "chat-1", "request": "r", "action": "earlier", "turn": shown[0].ID})
		if reply.Status != "done" {
			t.Fatalf("an earlier part on the Web: %+v", reply)
		}
		shown = slices.Concat(reply.Turns, shown)
		if !reply.More {
			cut = reply.Cut
			break
		}
	}
	if len(shown) != turns+1-removed || shown[0].Prompt != "question 10" || !cut {
		t.Errorf("the Web has %d turns from %q, cut %v", len(shown), shown[0].Prompt, cut)
	}
	chatWaitFor(t, "the cut in the terminal", func() bool {
		c.key(t.Context(), KeyEvent{Type: KeyPgUp})
		consoleThreadText(c, 80, 40)
		return c.pastNote() == "Cut here: earlier history is not kept."
	})
	if got := consoleThreadText(c, 80, 40); strings.Contains(got, "question 9") || !strings.Contains(got, "question 10") {
		t.Errorf("at the top the terminal shows\n%s", got)
	}
}
