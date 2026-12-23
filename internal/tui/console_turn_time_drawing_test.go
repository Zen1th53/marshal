//go:build linux

package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// The turn time asks for a new picture every second only while it is shown and
// the turn runs. After the end it stands still and nothing is drawn for it.
func TestTurnTimeAsksForPicturesOnlyWhileATurnRuns(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "turn-drawing")
	t.Cleanup(w.Close)
	h := &timedHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}}
	w.executionClient = h
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	if w.palette == nil {
		w.palette = &CommandPalette{}
	}
	w.palette.consoleStatus = newConsoleStatus("owner")
	c := w.mountedConsole()
	if c == nil {
		t.Fatal("no Console is open")
	}
	w.consoleThreadCurrent() // starts to follow the conversation
	c.thread = nil           // the status line alone, not the thread beside it
	show := func(on bool) {
		c.editor.Preference.Layout = settingscatalog.StatusLayout()
		if on {
			c.editor.Preference.Layout = settingscatalog.StatusLayout("turn")
		}
	}
	now := time.Now()
	for _, id := range []control.TurnID{"m1", "m2"} {
		h.add(control.JournalRecord{Turn: id, State: "running", Text: "work", At: now})
		show(true)
		chatWaitFor(t, "the pictures of a running turn", w.consoleTurnRuns)
		show(false)
		if w.consoleTurnRuns() {
			t.Fatal("a turn time that is switched off asks for pictures")
		}
		show(true)
		h.add(control.JournalRecord{Turn: id, Kind: "result", At: now.Add(time.Second)})
		chatWaitFor(t, "the end of the pictures", func() bool { return !w.consoleTurnRuns() })
		if turn := w.chatTurnTime(); turn == nil || turn.EndedAt.Sub(turn.StartedAt) != time.Second {
			t.Fatalf("the ended turn is shown as %+v", turn)
		}
	}
}
