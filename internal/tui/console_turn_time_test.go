//go:build linux

package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
)

type timedHost struct {
	*journalHost
	turn *control.TurnFacts
}

func (h *timedHost) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if _, ok := c.Operation.(control.ReadFacts); ok {
		h.mu.Lock()
		defer h.mu.Unlock()
		return control.SessionReply{Facts: &control.SessionFacts{Turn: h.turn}}, nil
	}
	return h.journalHost.SessionOperation(ctx, c)
}

// The time of a turn runs from its start to its end in the journal, keeps the
// first words when another turn follows, and is not shown for a message that
// was not sent.
func TestTurnTimeOfAHostedConversation(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "turn-time")
	t.Cleanup(w.Close)
	h := &timedHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}}
	w.executionClient = h
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	w.consoleThreadCurrent() // as the Console does
	start := time.Now().Add(-time.Minute).Truncate(time.Second)
	text := func() string {
		b := vm.Board{Now: start.Add(12 * time.Second)}
		w.collectV2Marshal(&b)
		turn := vm.ProjectConsole(b).Status.Turn
		if turn == nil {
			return ""
		}
		full, _ := vm.TurnText(*turn, b.Now)
		return full
	}
	want := func(what, line string) {
		t.Helper()
		chatWaitFor(t, what, func() bool { return text() == line })
	}
	h.add(control.JournalRecord{Turn: "m1", State: "running", Text: "one", At: start})
	want("a running turn", "12s")
	hostSeen := func(lost time.Time) {
		w.attached.mu.Lock()
		w.attached.lost = lost
		w.attached.mu.Unlock()
	}
	hostSeen(time.Now().Add(-hostGoneAfter - time.Second))
	want("no running time without the host", "")
	hostSeen(time.Time{})
	want("the running turn again", "12s")

	first := start.Add(3250 * time.Millisecond)
	h.mu.Lock()
	h.turnFacts("m1", start, &first)
	h.mu.Unlock()
	h.add(control.JournalRecord{Turn: "m1", Kind: "text", Text: "answer", At: start.Add(8 * time.Second)})
	want("the first words", "12s · first words 3.2s")

	h.mu.Lock()
	h.turnFacts("notice", start.Add(9*time.Second), nil)
	h.mu.Unlock()
	h.add(control.JournalRecord{Turn: "m1", Kind: "result", At: start.Add(9 * time.Second)})
	want("the end of the turn", "9s · first words 3.2s")

	h.add(control.JournalRecord{Turn: "m2", State: "running", Text: "two", At: start.Add(10 * time.Second)})
	want("the next turn", "2s")
	h.add(control.JournalRecord{Turn: "m2", State: "interrupted", Text: "two", At: start.Add(11 * time.Second)})
	want("nothing for a message that was not sent", "")
}

func (h *timedHost) turnFacts(id control.Ref, start time.Time, first *time.Time) {
	h.turn = &control.TurnFacts{ID: id, StartedAt: &start, FirstWordsAt: first}
}
