//go:build linux

package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// An answer to a notice of Marshal that a change of the mode cut off says so,
// but does not ask the owner to send again what the owner never wrote.
func TestCutAnswerToANoticeAsksForNothing(t *testing.T) {
	at := time.Date(2026, 5, 4, 9, 41, 0, 0, time.UTC)
	records := func(fromMarshal bool) []control.JournalRecord {
		prompt := control.Text("Build the export.")
		if fromMarshal {
			prompt = ""
		}
		return []control.JournalRecord{
			{Seq: 1, At: at, Turn: "t", State: "running", Text: prompt, FromMarshal: fromMarshal},
			{Seq: 2, At: at, Turn: "t", Kind: string(chattransport.EventText), Message: "m", Text: "I am half way"},
			{Seq: 3, At: at, Turn: "t", State: "interrupted", CutBy: "auto", FromMarshal: fromMarshal},
		}
	}
	entries, more := journalChatEntries(records(true))
	if len(entries) != 2 || entries[0].Role != chat.Marshal || entries[0].CutOff || entries[1].Role != chat.Note || entries[1].Text != vm.CutOffWords("auto") {
		t.Fatalf("after a notice: %+v", entries)
	}
	if len(more) != 1 || more[0].Text != entries[1].Text {
		t.Fatalf("beside the provider's own history: %+v", more)
	}
	entries, _ = journalChatEntries(records(false))
	if len(entries) != 3 || entries[0].Role != chat.You || !entries[1].CutOff || entries[2].Text != vm.CutOffLine("auto") || entries[2].Text == vm.CutOffWords("auto") {
		t.Fatalf("after the owner's message: %+v", entries)
	}
}

// A question of the agent still waits after Marshal answered an order itself.
func TestAQuestionStillWaitsAfterMarshalsOwnAnswer(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	said := func(turn, text string, own bool) vm.ThreadRecord {
		return vm.ThreadRecord{Own: own, Event: chattransport.Event{Kind: chattransport.EventText, TurnID: turn, Text: text}}
	}
	starts := vm.ThreadRecord{Own: true, State: vm.ThreadRunning, Turn: chattransport.Turn{ID: "o", Text: "merge order-1"}}
	log := &consoleThreadLog{}
	showThread(t, w, log)
	for _, c := range []struct {
		name    string
		records []vm.ThreadRecord
		want    bool
	}{
		{"a question", []vm.ThreadRecord{said("a", "Shall I go on?", false)}, true},
		{"then an order that Marshal carried out", []vm.ThreadRecord{said("a", "Shall I go on?", false), starts, said("o", "order-1 is merged.", true)}, true},
		{"a question in Marshal's own answer", []vm.ThreadRecord{said("a", "It is done.", false), starts, said("o", "Which task?", true)}, false},
		{"then a statement of the agent", []vm.ThreadRecord{said("a", "Shall I go on?", false), said("b", "It is done.", false)}, false},
		{"then an answer that is not finished", []vm.ThreadRecord{said("a", "Shall I go on?", false),
			{Event: chattransport.Event{Kind: chattransport.EventTextDelta, TurnID: "b", Text: "Well?"}}}, false},
	} {
		log.mu.Lock()
		log.records = c.records
		log.mu.Unlock()
		if got := w.conversationAsks(); got != c.want {
			t.Errorf("%s: asks = %v", c.name, got)
		}
	}
}

// Only a message of the owner that came after the mark means that the host took
// the owner's words.
func TestOnlyTheOwnersNewMessageCountsAsTaken(t *testing.T) {
	record := func(seq uint64, state vm.ThreadState) vm.ThreadRecord { return vm.ThreadRecord{Seq: seq, State: state} }
	own, notice := record(6, vm.ThreadRunning), record(6, vm.ThreadRunning)
	own.Own, notice.FromMarshal = true, true
	waits := func(m control.QueuedMessage) *control.MessageQueue {
		m.ID = "new"
		return &control.MessageQueue{Messages: []control.QueuedMessage{{ID: "old", State: "intent"}, m}}
	}
	for _, c := range []struct {
		name   string
		record vm.ThreadRecord
		queue  *control.MessageQueue
		want   bool
	}{
		{"nothing", vm.ThreadRecord{}, nil, false},
		{"a message from before", record(5, vm.ThreadRunning), nil, false},
		{"a running message", record(6, vm.ThreadRunning), nil, true},
		{"a queued message", record(6, vm.ThreadQueued), nil, true},
		{"a refused message", record(6, vm.ThreadRefused), nil, false},
		{"an order Marshal carried out", own, nil, false},
		{"a notice of Marshal", notice, nil, false},
		{"a new message that waits", vm.ThreadRecord{}, waits(control.QueuedMessage{State: "intent"}), true},
		{"a new message that was refused", vm.ThreadRecord{}, waits(control.QueuedMessage{State: "refused"}), false},
		{"a notice that waits", vm.ThreadRecord{}, waits(control.QueuedMessage{State: "intent", FromMarshal: true}), false},
	} {
		log := &consoleThreadLog{records: []vm.ThreadRecord{c.record}, queue: c.queue}
		if got := log.tookHosted(consoleThreadMark{n: 5, waiting: "\x00old\x00"}); got != c.want {
			t.Errorf("%s: taken = %v", c.name, got)
		}
	}
}

// Activity follows what the host says about the messages it was handed.
func TestHandedMessagesFollowWhatTheHostSays(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	var handed []sayEcho
	for i, id := range []string{"gone", "waits", "refused", "running"} {
		e := sayEcho{id: i + 1, turnID: id, Text: id, State: sayQueued, handed: true}
		handed = append(handed, e)
		w.sayNote(e)
	}
	state := func() map[string]string {
		w.say.mu.Lock()
		defer w.say.mu.Unlock()
		out := map[string]string{}
		for _, e := range w.say.echo {
			out[e.turnID] = e.State
		}
		return out
	}
	log := &consoleThreadLog{}
	w.settleHanded(handed, log) // the host has not said anything yet
	if got := state(); len(got) != 4 || got["gone"] != sayQueued {
		t.Fatalf("before the host answered: %v", got)
	}
	log.queue = &control.MessageQueue{Messages: []control.QueuedMessage{
		{ID: "waits", State: "intent"}, {ID: "refused", State: "refused"}, {ID: "running", State: "acknowledged"}}}
	w.settleHanded(handed, log)
	got := state()
	if _, there := got["gone"]; there || len(got) != 3 || got["waits"] != sayQueued || got["refused"] != sayFailed || got["running"] != saySent {
		t.Fatalf("after the host answered: %v", got)
	}
}
