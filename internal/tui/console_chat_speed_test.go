//go:build linux

package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
)

func usedBy(tokens int64, took time.Duration) *control.UsageReading {
	return &control.UsageReading{OutputTokens: &tokens, ModelTime: &took}
}

// The speed of the Marshal chat comes from the replies in the host's journal:
// the last ten of one process and one model, and only those that the provider
// measured.
func TestSpeedOfAHostedConversation(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "chat-speed")
	t.Cleanup(w.Close)
	h := &timedHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}}
	w.executionClient = h
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	log := w.consoleThreadCurrent() // as the Console does
	generation := uint64(1)
	reply := func(model string, used *control.UsageReading) {
		h.add(control.JournalRecord{Generation: generation, Turn: "m1", State: "running", Text: "one"},
			control.JournalRecord{Generation: generation, Kind: "session", Model: model},
			control.JournalRecord{Generation: generation, Turn: "m1", Kind: "result", Usage: used})
	}
	want := func(what string, rate float64, replies int) {
		t.Helper()
		h.mu.Lock()
		head := uint64(len(h.records))
		h.mu.Unlock()
		chatWaitFor(t, what+": the journal", func() bool { return log.place().Seq == head })
		b := vm.Board{Now: time.Now()}
		w.collectV2Marshal(&b)
		got := 0.0
		if b.Marshal.Rate != nil {
			got = *b.Marshal.Rate
		}
		if got != rate || b.Marshal.RateSamples != replies {
			t.Fatalf("%s: %v over %d replies, want %v over %d", what, got, b.Marshal.RateSamples, rate, replies)
		}
	}
	tokens := int64(900)
	reply("model-a", &control.UsageReading{OutputTokens: &tokens})
	want("a provider without a model time", 0, 0)
	reply("model-a", usedBy(2000, 50*time.Second))
	want("one reply", 40, 1)
	reply("model-a", nil)
	reply("model-a", usedBy(1000, 10*time.Second))
	want("two measured replies", 50, 2)
	reply("model-b", nil)
	want("another model", 0, 0)
	for range 11 {
		reply("model-b", usedBy(300, 3*time.Second))
	}
	want("many replies", 100, 10)
	generation++
	reply("model-b", nil)
	want("another process", 0, 0)
	reply("model-b", usedBy(80, 2*time.Second))
	want("the new process", 40, 1)

	// The next host continues the conversation. Its new process has said nothing
	// yet, and its first reply cannot be measured.
	h.mu.Lock()
	h.epoch, h.process = "two", generation+1
	h.mu.Unlock()
	h.hub.Publish("chat-1", 0)
	chatWaitFor(t, "the next host", func() bool { return log.place().HostEpoch == "two" })
	want("a restart", 0, 0)
	generation++
	reply("model-b", nil)
	want("the first reply after a restart", 0, 0)
	reply("model-b", usedBy(90, time.Second))
	want("the second reply after a restart", 90, 1)
}
