//go:build linux

package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
)

// timedConversation is a window that follows a conversation with these records.
func timedConversation(t *testing.T, session string, records ...control.JournalRecord) (*Workspace, *timedHost, *consoleThreadLog) {
	t.Helper()
	w, _ := receiptTestWorkspace(t, session)
	t.Cleanup(w.Close)
	h := &timedHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}}
	h.add(records...)
	w.executionClient = h
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	return w, h, w.consoleThreadCurrent()
}

// nextRun starts the host again: it knows nothing about the turn any more.
func (h *timedHost) nextRun(t *testing.T, log *consoleThreadLog) {
	t.Helper()
	h.mu.Lock()
	h.epoch, h.turn = "two", nil
	h.mu.Unlock()
	h.hub.Publish("chat-1", 0)
	chatWaitFor(t, "the next run of the host", func() bool { return log.place().HostEpoch == "two" })
}

func shownTurnTime(w *Workspace, now time.Time) string {
	b := vm.Board{Now: now}
	w.collectV2Marshal(&b)
	turn := vm.ProjectConsole(b).Status.Turn
	if turn == nil {
		return ""
	}
	full, _ := vm.TurnText(*turn, now)
	return full
}

func TestFirstWordsStayWhenTheHostStartsAgainDuringATurn(t *testing.T) {
	start := time.Now().Add(-time.Minute).Truncate(time.Second)
	w, h, log := timedConversation(t, "first-words-kept", control.JournalRecord{Turn: "m1", State: "running", Text: "one", At: start})
	first := start.Add(3250 * time.Millisecond)
	h.mu.Lock()
	h.turnFacts("m1", start, &first)
	h.mu.Unlock()
	h.add(control.JournalRecord{Turn: "m1", Kind: "text", Message: "m", Text: "answer", At: start.Add(8 * time.Second)})
	now := start.Add(12 * time.Second)
	chatWaitFor(t, "the first words", func() bool { return shownTurnTime(w, now) == "12s · first words 3.2s" })

	h.nextRun(t, log)
	if got := shownTurnTime(w, now); got != "12s · first words 3.2s" {
		t.Errorf("after the next run of the host: %q", got)
	}
	h.add(control.JournalRecord{Turn: "m1", Kind: "result", At: start.Add(9 * time.Second)})
	chatWaitFor(t, "the end of the turn", func() bool { return shownTurnTime(w, now) == "9s · first words 3.2s" })

	// They belong to that turn only.
	h.add(control.JournalRecord{Turn: "m2", State: "running", Text: "two", At: start.Add(10 * time.Second)})
	chatWaitFor(t, "the next turn", func() bool { return shownTurnTime(w, now) == "2s" })
}

// The display keeps only a part of an endless turn. Its time does not depend on
// what is kept, for a window that was there and for one that is opened later.
func TestTimeOfATurnWithMoreRecordsThanAreKept(t *testing.T) {
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	running := control.JournalRecord{Turn: "m1", State: "running", Text: "one", At: start}
	result := control.JournalRecord{Turn: "m1", Kind: "result", At: start.Add(9 * time.Second)}
	parts := make([]control.JournalRecord, 2*consoleThreadRecords+100)
	for i := range parts {
		parts[i] = control.JournalRecord{Turn: "m1", Kind: "text", Message: "m", Text: "part", At: start.Add(time.Second)}
	}
	now := start.Add(30 * time.Second)
	t.Run("followed", func(t *testing.T) {
		w, h, log := timedConversation(t, "long-turn-followed", running)
		h.add(parts...)
		chatWaitFor(t, "the long turn", func() bool { return log.place().Seq == uint64(len(parts))+1 })
		if got := shownTurnTime(w, now); got != "30s" {
			t.Errorf("a running turn shows %q", got)
		}
		h.add(result)
		chatWaitFor(t, "the end of the turn", func() bool { return shownTurnTime(w, now) == "9s" })
	})
	t.Run("opened later", func(t *testing.T) {
		w, _, _ := timedConversation(t, "long-turn-later", append(append([]control.JournalRecord{running}, parts...), result)...)
		chatWaitFor(t, "the turn that has ended", func() bool { return shownTurnTime(w, now) == "9s" })
	})
}

// Nobody saw how the turn ended. The hours until somebody settled it are not
// its time.
func TestTurnSettledHoursAfterTheHostDiedShowsNoTime(t *testing.T) {
	start := time.Now().Add(-4 * time.Hour).Truncate(time.Second)
	settled := start.Add(3 * time.Hour)
	w, h, log := timedConversation(t, "settled-late", control.JournalRecord{Turn: "m1", State: "running", Text: "one", At: start})
	chatWaitFor(t, "the running turn", func() bool { return shownTurnTime(w, start.Add(12*time.Second)) == "12s" })
	h.mu.Lock()
	h.records = append(h.records, control.JournalRecord{Seq: 2, Turn: "m1", State: "interrupted", Text: "one", At: settled})
	h.mu.Unlock()
	h.nextRun(t, log)
	if got := shownTurnTime(w, settled.Add(time.Second)); got != "" {
		t.Errorf("a turn that nobody saw the end of shows %q", got)
	}
	h.add(control.JournalRecord{Turn: "m2", State: "running", Text: "two", At: settled.Add(time.Minute)})
	chatWaitFor(t, "the next turn", func() bool { return shownTurnTime(w, settled.Add(time.Minute+5*time.Second)) == "5s" })
}
