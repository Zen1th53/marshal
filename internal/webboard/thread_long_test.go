package webboard

import (
	"strconv"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

// The Board hands the page a window of the newest records. A conversation far
// longer than what can be masked at once still shows its newest part, and a row
// keeps its key when older records leave the window.
func TestThreadFrameOfAVeryLongConversation(t *testing.T) {
	const (
		window  = 4096 // the terminal's own bound for one conversation
		perTurn = 4
		total   = 12000
	)
	all := make([]vm.ThreadRecord, 0, total)
	add := func(r vm.ThreadRecord) {
		r.SessionID, r.Seq = "one", uint64(len(all)+1)
		all = append(all, r)
	}
	for i := 0; len(all) < total; i++ {
		n := strconv.Itoa(i)
		add(vm.ThreadRecord{Turn: ct.Turn{Owner: true, ID: "turn-" + n, Text: "question " + n}, State: vm.ThreadRunning})
		add(vm.ThreadRecord{Event: ct.Event{Kind: ct.EventToolUse, TurnID: "turn-" + n, ToolID: "tool-" + n, ToolName: "Read"}})
		add(vm.ThreadRecord{Event: ct.Event{Kind: ct.EventText, TurnID: "turn-" + n, MessageID: "message-" + n, Text: "answer " + n}})
		add(vm.ThreadRecord{Event: ct.Event{Kind: ct.EventResult, TurnID: "turn-" + n}})
	}
	shown := func(end int) *Thread {
		t.Helper()
		s := Server{actKey: []byte("fixture")}
		first := end - window
		records := make([]vm.ThreadRecord, window)
		copy(records, all[first:end])
		for i := range records {
			records[i].Seq = uint64(i + 1)
		}
		s.ConfigureThread(func() (ThreadSource, bool) {
			return ThreadSource{Session: "one", Conversation: "one", Records: records, First: uint64(first), Truncated: true}, true
		})
		got := s.frameThread()
		if got == nil || !got.Available || !got.Truncated || len(got.Turns) < 2 {
			t.Fatalf("no conversation at record %d: %+v", end, got)
		}
		return got
	}
	got := shown(total)
	newest := got.Turns[len(got.Turns)-1]
	want := strconv.Itoa(total/perTurn - 1)
	if newest.Prompt != "question "+want || len(newest.Blocks) == 0 || newest.Blocks[len(newest.Blocks)-1].Text != "answer "+want {
		t.Fatalf("the newest turn is %+v, want number %s", newest, want)
	}
	before := shown(total - perTurn)
	if last := before.Turns[len(before.Turns)-1]; last.ID != got.Turns[len(got.Turns)-2].ID {
		t.Error("a row got another key when older records left the window")
	}
}
