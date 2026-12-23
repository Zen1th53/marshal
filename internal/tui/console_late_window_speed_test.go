//go:build linux

package tui

import (
	"fmt"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
)

// A window opened late reads only the newest part of the conversation, so its
// model speed can cover fewer replies than that of a window that was there all
// the time. It is the true speed of the replies it covers, and both windows show
// the same as soon as enough replies followed.
func TestModelSpeedInAWindowOpenedLate(t *testing.T) {
	at := time.Now().Add(-time.Hour)
	turns := 0
	reply := func(used *control.UsageReading, texts int) (records []control.JournalRecord) {
		turns++
		turn := control.Ref(fmt.Sprintf("m%d", turns))
		records = append(records, control.JournalRecord{Generation: 1, Turn: turn, State: "running", Text: "one", At: at})
		for range texts {
			records = append(records, control.JournalRecord{Generation: 1, Turn: turn, Kind: "text", Message: "reply-" + turn, Text: "more", At: at})
		}
		return append(records, control.JournalRecord{Generation: 1, Turn: turn, Kind: "result", Usage: used, At: at})
	}
	speed := func(w *Workspace) (float64, int) {
		b := vm.Board{Now: time.Now()}
		w.collectV2Marshal(&b)
		if b.Marshal.Rate == nil {
			return 0, 0
		}
		return *b.Marshal.Rate, b.Marshal.RateSamples
	}
	early, h, log := timedConversation(t, "speed-early", reply(usedBy(400, 10*time.Second), 0)...)
	followed := func(what string, log *consoleThreadLog) {
		t.Helper()
		h.mu.Lock()
		head := uint64(len(h.records))
		h.mu.Unlock()
		chatWaitFor(t, what, func() bool { return log.place().Seq == head })
	}
	// The window is early only once it has read its start.
	followed("the early window", log)
	for range 4 {
		h.add(reply(usedBy(400, 10*time.Second), 0)...)
	}
	// Long replies without a measured time: more than one read of the journal.
	for range 2 * consoleJournalTurns {
		h.add(reply(nil, 100)...)
	}
	h.add(reply(usedBy(1000, 10*time.Second), 0)...)
	followed("the early window", log)
	if rate, replies := speed(early); rate != 50 || replies != 6 {
		t.Fatalf("the early window: %v over %d replies, want 50 over 6", rate, replies)
	}

	late, _ := receiptTestWorkspace(t, "speed-late")
	t.Cleanup(late.Close)
	late.executionClient = h
	late.chat.mu.Lock()
	late.chat.tr = journalChat{newFakeChatTransport()}
	late.chat.mu.Unlock()
	lateLog := late.consoleThreadCurrent()
	followed("the late window", lateLog)
	if rate, replies := speed(late); rate != 100 || replies != 1 {
		t.Fatalf("the late window: %v over %d replies, want 100 over the one it has read", rate, replies)
	}

	for range 10 {
		h.add(reply(usedBy(200, 10*time.Second), 0)...)
	}
	followed("the early window", log)
	followed("the late window", lateLog)
	for name, w := range map[string]*Workspace{"early": early, "late": late} {
		if rate, replies := speed(w); rate != 20 || replies != 10 {
			t.Errorf("the %s window: %v over %d replies, want 20 over 10", name, rate, replies)
		}
	}
}
