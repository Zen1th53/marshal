package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// A window that follows the host draws a turn that a notice of Marshal started
// without calling it the owner's, and without asking to send it again when a
// change of the mode cut it off. An order that Marshal answered itself is no
// turn of the agent there.
func TestTurnOfANoticeInAnAttachedWindow(t *testing.T) {
	c := &clientChat{turns: map[string]chattransport.Turn{}}
	at := time.Date(2026, 5, 4, 9, 41, 0, 0, time.UTC)
	begun := c.events(control.JournalRecord{Turn: "n", State: "running", FromMarshal: true, At: at})
	if len(begun) != 1 || begun[0].Kind != app.HostTurnBegan || begun[0].Text != "" || !begun[0].At.Equal(at) || c.turns["n"].Owner {
		t.Fatalf("a notice: %+v, %+v", begun, c.turns["n"])
	}
	c.events(control.JournalRecord{Turn: "m", State: "running", Text: "Build it."})
	if !c.turns["m"].Owner {
		t.Fatal("the owner's message is not the owner's")
	}
	cut := func(fromMarshal bool) string {
		events := c.events(control.JournalRecord{Turn: "x", State: "interrupted", CutBy: "auto", FromMarshal: fromMarshal})
		if len(events) != 2 || events[0].Kind != chattransport.EventResult || events[1].Kind != chatNote {
			t.Fatalf("a cut turn: %+v", events)
		}
		return events[1].Text
	}
	if got := cut(true); got != vm.CutOffWords("auto") {
		t.Errorf("a cut notice says %q", got)
	}
	if got := cut(false); got != vm.CutOffLine("auto") {
		t.Errorf("a cut message says %q", got)
	}
	if got := c.events(control.JournalRecord{Turn: "o", State: "running", Text: "merge order-1", Own: true}); got != nil {
		t.Errorf("an order that Marshal answered: %+v", got)
	}
}

// Another engine in the same conversation starts its speed from nothing.
func TestSpeedStartsAgainWithAnotherEngine(t *testing.T) {
	tokens, took := int64(200), 2*time.Second
	reply := func(generation uint64) control.JournalRecord {
		return control.JournalRecord{Generation: generation, Kind: string(chattransport.EventResult), Usage: &control.UsageReading{OutputTokens: &tokens, ModelTime: &took}}
	}
	for name, next := range map[string]control.JournalRecord{
		"a hand-over":     {Generation: 1, Kind: string(chattransport.EventHandOver)},
		"another process": {Generation: 2, Kind: string(chattransport.EventSession)},
		"another model":   {Generation: 1, Kind: string(chattransport.EventSession), OtherModel: true},
	} {
		var s journalSpeed
		s.follow(reply(1))
		if rate, ok := s.rate(); !ok || rate != 100 {
			t.Fatalf("one reply: %v, %v", rate, ok)
		}
		s.follow(next)
		if rate, ok := s.rate(); ok {
			t.Errorf("after %s the speed is still %v", name, rate)
		}
		s.follow(reply(next.Generation))
		if rate, ok := s.rate(); !ok || rate != 100 {
			t.Errorf("after %s and a reply: %v, %v", name, rate, ok)
		}
	}
}
