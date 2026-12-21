package webboard

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

func TestThreadFrameAbsent(t *testing.T) {
	f := FromBoard(vm.Board{Chat: vm.Chat{Bound: true}, MarshalSays: vm.MarshalSays{Text: "last"}})
	body, err := encodeFrame(f)
	if err != nil || f.V != 1 || bytes.Contains(body, []byte(`"thread":`)) {
		t.Fatal("legacy frame changed", err)
	}
	s := Server{actKey: []byte("fixture")}
	snap := vm.Thread{Available: true, Turns: []vm.ThreadTurn{{ID: "turn", Prompt: "hello"}}}
	for _, got := range []*Thread{
		s.threadForFrame("", "", snap, []string{}),
		s.threadForFrame("a", "b", snap, []string{}),
		s.threadForFrame("a", "a", snap, nil),
		s.threadForFrame("a", "a", vm.Thread{}, []string{}),
		(&Server{}).threadForFrame("a", "a", snap, []string{}),
	} {
		if got != nil {
			t.Fatal("thread without verified source, key or policy")
		}
	}
	gap := s.threadForFrame("a", "a", vm.Thread{Resync: true}, []string{})
	if gap == nil || gap.Available || !gap.Resync || gap.Turns == nil || len(gap.Turns) != 0 {
		t.Fatal("missing initial gap")
	}
}

func TestThreadFrameReplay(t *testing.T) {
	s := Server{actKey: []byte("fixture")}
	const session, turn = "hidden-session", "hidden-turn"
	records := []vm.ThreadRecord{{SessionID: session, Seq: 1, Turn: ct.Turn{Owner: true, ID: turn, Text: "/marshal build T1"}, State: vm.ThreadRunning}}
	for _, e := range []ct.Event{
		{Kind: ct.EventToolUse, ToolName: "Read", ToolID: "hidden-tool", ToolInput: "hidden-input"},
		{Kind: ct.EventTextDelta, MessageID: "hidden-message", Text: "hello hidden-"},
		{Kind: ct.EventTextDelta, MessageID: "hidden-message", Text: "value done"},
		{Kind: ct.EventText, MessageID: "hidden-message", Text: "hello again"},
		{Kind: ct.EventToolResult, ToolID: "hidden-tool", Text: "hidden-output", IsError: true},
		{Kind: ct.EventError, Text: "hidden-diagnostic"},
		{Kind: ct.EventResult, Text: "hidden-result"},
	} {
		e.TurnID = turn
		records = append(records, vm.ThreadRecord{SessionID: session, Seq: uint64(len(records) + 1), Event: e})
	}
	frame := func(r []vm.ThreadRecord) (ThreadTurn, []byte) {
		t.Helper()
		f := FromBoard(vm.Board{})
		f.Thread = s.threadForFrame(session, session, vm.ProjectThread(r), []string{"hidden-value"})
		body, key, err := encodeFrameKeyed(f)
		if err != nil || bytes.Contains(body, []byte("hidden-")) {
			t.Fatal("unsafe frame", err)
		}
		var wire struct{ Thread *Thread }
		if err := json.Unmarshal(body, &wire); err != nil || wire.Thread == nil || !wire.Thread.Available || len(wire.Thread.Turns) != 1 || len(wire.Thread.Turns[0].Blocks) != 2 {
			t.Fatal("bad snapshot", err)
		}
		return wire.Thread.Turns[0], key
	}
	first, k1 := frame(records[:3])
	next, k2 := frame(records[:4])
	final, k3 := frame(records)
	_, replayed := frame(append(records, records...))
	if bytes.Equal(k1, k2) || bytes.Equal(k2, k3) || !bytes.Equal(k3, replayed) {
		t.Fatal("incorrect frame change key")
	}
	for _, row := range []ThreadTurn{first, next, final} {
		if row.ID == "" || row.ID != first.ID || row.Prompt != "/marshal build T1" || row.Blocks[0].Kind != "tool_use" || row.Blocks[1].Kind != "text" {
			t.Fatal("turn or block order changed")
		}
		for i, b := range row.Blocks {
			if b.ID == "" || b.ID != first.Blocks[i].ID || b.ID == row.ID {
				t.Fatal("unstable block key")
			}
		}
	}
	if first.State != "running" || first.Blocks[0].State != "running" || next.Blocks[1].State != "streaming" || final.State != "complete" || final.Blocks[0].State != "failed" || final.Blocks[0].Text != "Read" || final.Blocks[1].Text != "hello again" {
		t.Fatal("incorrect projected outcomes")
	}
	gap := s.threadForFrame(session, session, vm.ProjectThread(append(records[:3:3], records[4])), []string{"hidden-value"})
	if !gap.Resync || strings.Contains(gap.Turns[0].Blocks[1].Text, "hidden-") || gap.Turns[0].State != "unavailable" || gap.Turns[0].Blocks[1].State != "unavailable" {
		t.Fatal("gap implied live output")
	}
}

func TestThreadFrameBoundsAndPrivacy(t *testing.T) {
	s := Server{actKey: []byte("fixture")}
	private := "keep hidden\u202e-value --password hidden-flag /tmp/hidden-file C:\\hidden-dir hidden-name@example.invalid"
	snap := vm.Thread{Available: true}
	for i := 0; i < 17; i++ {
		snap.Turns = append(snap.Turns, vm.ThreadTurn{ID: strconv.Itoa(i), Prompt: strconv.Itoa(i), State: vm.ThreadQueued})
	}
	snap.Turns[2].Prompt = strings.Repeat("x ", 2048)
	snap.Turns[3].Prompt = "MARSHAL PROTOCOL hidden-instructions"
	last := &snap.Turns[16]
	last.Prompt = private
	for i := 0; i < 17; i++ {
		last.Blocks = append(last.Blocks, vm.ThreadBlock{ID: 1<<60 + uint64(i), Kind: ct.EventText, State: vm.ThreadComplete, Text: private})
	}
	last.Blocks[2].Text = strings.Repeat("界", 1400)
	last.Blocks[3].Text = strings.Repeat("x ", 2048)
	mapFor := func(source string) *Thread {
		return s.threadForFrame(source, source, snap, []string{"hidden-value", "x "})
	}
	got, other := mapFor("a"), mapFor("b")
	if !got.Truncated || len(got.Turns) != 16 || got.Turns[0].Prompt != "1" {
		t.Fatal("turn window")
	}
	if prompt := got.Turns[1].Prompt; len(prompt) > 4096 || !utf8.ValidString(prompt) || strings.Contains(prompt, "x ") {
		t.Fatal("unbounded or unmasked prompt")
	}
	row := got.Turns[15]
	if len(row.Blocks) != 16 || row.ID == other.Turns[15].ID || row.Blocks[0].ID == other.Turns[15].Blocks[0].ID || row.Blocks[0].ID == row.Blocks[1].ID {
		t.Fatal("block window or source scope")
	}
	if !strings.HasPrefix(row.Prompt, "keep ") || row.Blocks[0].Text != row.Prompt {
		t.Fatal("lost safe prefix")
	}
	for _, b := range row.Blocks {
		if len(b.Text) > 4096 || !utf8.ValidString(b.Text) {
			t.Fatal("unbounded output")
		}
	}
	body, err := json.Marshal(got)
	if err != nil || bytes.Contains(body, []byte("hidden")) || bytes.Contains(body, []byte("1152921504606846976")) {
		t.Fatal("unsafe snapshot", err)
	}
}

func TestThreadFrameMissingStates(t *testing.T) {
	s := Server{actKey: []byte("fixture")}
	snap := vm.Thread{Available: true, Turns: []vm.ThreadTurn{
		{ID: "one", Prompt: "hello", State: "unknown", Blocks: []vm.ThreadBlock{
			{ID: 1, Kind: ct.EventToolUse, Text: "Read"},
			{ID: 2, Kind: ct.EventError, Text: "diagnostic"},
			{ID: 3, Kind: ct.EventText, State: vm.ThreadFailed, Text: "partial"},
		}},
		{ID: "two", Prompt: "next", State: vm.ThreadRefused},
	}}
	got := s.threadForFrame("a", "a", snap, []string{})
	row := got.Turns[0]
	if !got.Truncated || row.State != "unavailable" || len(row.Blocks) != 2 || row.Blocks[0].State != "unavailable" || row.Blocks[1].State != "unavailable" || got.Turns[1].State != "refused" || got.Turns[1].Blocks == nil {
		t.Fatal("unverified outcome or missing array")
	}
}

// Pin the exact v1 conversation shape, including the spelling of every key.
// Go's JSON decoder on its own accepts case-insensitive matches.
func TestThreadFrameJSON(t *testing.T) {
	f := FromBoard(vm.Board{})
	f.Thread = &Thread{Available: true, Turns: []ThreadTurn{{
		ID: "a", State: "running", Prompt: "hello",
		Blocks: []ThreadBlock{{ID: "b", Kind: "text", State: "streaming", Text: "hi"}},
	}}}
	body, err := encodeFrame(f)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	const want = `{"available":true,"resync":false,"truncated":false,"turns":[{"id":"a","state":"running","prompt":"hello","blocks":[{"id":"b","kind":"text","state":"streaming","text":"hi"}]}]}`
	if string(fields["thread"]) != want {
		t.Fatal("unexpected conversation wire format")
	}
}
