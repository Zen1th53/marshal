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
	records := []vm.ThreadRecord{{SessionID: "a", Seq: 1, Turn: ct.Turn{Owner: true, ID: "turn", Text: "hello"}, State: vm.ThreadRunning}}
	for _, got := range []*Thread{
		s.threadForFrame("", records, []string{}),
		s.threadForFrame("b", records, []string{}),
		s.threadForFrame("a", append(records, vm.ThreadRecord{SessionID: "b", Seq: 2}), []string{}),
		s.threadForFrame("a", records, nil),
		s.threadForFrame("a", nil, []string{}),
		(&Server{}).threadForFrame("a", records, []string{}),
	} {
		if got != nil {
			t.Fatal("thread without verified source, key or policy")
		}
	}
	gap := s.threadForFrame("a", []vm.ThreadRecord{{SessionID: "a", Seq: 2}}, []string{})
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
		f.Thread = s.threadForFrame(session, r, []string{"hidden-value"})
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
	gap := s.threadForFrame(session, append(records[:3:3], records[4]), []string{"hidden-value"})
	if !gap.Resync || strings.Contains(gap.Turns[0].Blocks[1].Text, "hidden-") || gap.Turns[0].State != "unavailable" || gap.Turns[0].Blocks[1].State != "unavailable" {
		t.Fatal("gap implied live output")
	}
}

func TestThreadFrameBoundsAndPrivacy(t *testing.T) {
	s := Server{actKey: []byte("fixture")}
	private := "keep hidden\u202e-value --password hidden-flag /tmp/hidden-file C:\\hidden-dir hidden-name@example.invalid"
	snap := vm.Thread{Available: true}
	for i := 0; i < 17; i++ {
		snap.Turns = append(snap.Turns, vm.ThreadTurn{ID: "turn-" + strconv.Itoa(i), Prompt: strconv.Itoa(i), State: vm.ThreadQueued})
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
		return s.mapThread(source, snap, []string{"hidden-value", "x "}, nil)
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
	got := s.mapThread("a", snap, []string{}, nil)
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

func encodedThreadReplay(t *testing.T, records []vm.ThreadRecord, known []string, forbidden ...string) *Thread {
	t.Helper()
	s := Server{actKey: []byte("fixture")}
	f := FromBoard(vm.Board{})
	f.Thread = s.threadForFrame(records[0].SessionID, records, known)
	body, err := encodeFrame(f)
	if err != nil || f.Thread == nil || !f.Thread.Available || len(f.Thread.Turns) != 1 {
		t.Fatal("missing replay frame", err)
	}
	for _, fragment := range forbidden {
		if bytes.Contains(body, []byte(fragment)) {
			t.Fatal("private replay fragment in frame")
		}
	}
	return f.Thread
}

func TestThreadFrameFinalBlockBoundaries(t *testing.T) {
	const session, turn = "sample-session", "sample-turn"
	records := []vm.ThreadRecord{
		{SessionID: session, Seq: 1, Turn: ct.Turn{Owner: true, ID: turn, Text: "hello"}, State: vm.ThreadRunning},
		{SessionID: session, Seq: 2, Event: ct.Event{TurnID: turn, Kind: ct.EventText, MessageID: "sample-message", Text: "before amber-"}},
		{SessionID: session, Seq: 3, Event: ct.Event{TurnID: turn, Kind: ct.EventText, MessageID: "sample-message", Text: "violet after"}},
		{SessionID: session, Seq: 4, Event: ct.Event{TurnID: turn, Kind: ct.EventResult}},
	}
	check := func(r []vm.ThreadRecord) *Thread {
		t.Helper()
		return encodedThreadReplay(t, r, []string{"amber-violet"}, "amber", "violet")
	}
	first := check(records[:2])
	final := check(records)
	blocks := final.Turns[0].Blocks
	if len(blocks) != 2 || blocks[0].ID != first.Turns[0].Blocks[0].ID || !strings.HasPrefix(blocks[0].Text, "before ") || !strings.HasSuffix(blocks[1].Text, " after") || blocks[0].State != "complete" || blocks[1].State != "complete" {
		t.Fatal("lost final text boundaries or safe prose")
	}
	gap := check(append(records[:2:2], records[3]))
	if !gap.Resync || gap.Turns[0].State != "unavailable" {
		t.Fatal("missing replay gap")
	}
	records[3].Event.Kind = ct.EventExit
	if check(records).Turns[0].State != "interrupted" {
		t.Fatal("missing interruption")
	}
}

func TestThreadFrameQuotedPaths(t *testing.T) {
	for _, path := range []string{"`/tmp/Quarterly Private Report.pdf`", `"/tmp/Quarterly Private Report.pdf"`, `'C:\Quarterly Private Report.pdf'`, `"C:\Quarterly Private Report.pdf"`, `'/tmp/Quarterly Private Report.pdf'`} {
		records := []vm.ThreadRecord{
			{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: "inspect " + path + " please"}, State: vm.ThreadRunning},
			{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: "sample-message", Text: "read " + path + " safely"}},
		}
		row := encodedThreadReplay(t, records, []string{}, "Quarterly", "Private Report", "Report.pdf").Turns[0]
		if !strings.HasSuffix(row.Prompt, " please") || len(row.Blocks) != 1 || !strings.HasSuffix(row.Blocks[0].Text, " safely") {
			t.Fatal("lost surrounding prose")
		}
	}
}

func TestThreadFrameEchoedIdentities(t *testing.T) {
	const echo = "hidden-host hidden-turn hidden-native hidden-message hidden-tool"
	records := []vm.ThreadRecord{
		{SessionID: "hidden-host", Seq: 1, Event: ct.Event{Kind: ct.EventSession, SessionID: "hidden-native"}},
		{SessionID: "hidden-host", Seq: 2, Turn: ct.Turn{Owner: true, ID: "hidden-turn", Text: "inspect " + echo}, State: vm.ThreadRunning},
		{SessionID: "hidden-host", Seq: 3, Event: ct.Event{TurnID: "hidden-turn", Kind: ct.EventToolUse, ToolName: "read " + echo, ToolID: "hidden-tool"}},
		{SessionID: "hidden-host", Seq: 4, Event: ct.Event{TurnID: "hidden-turn", Kind: ct.EventTextDelta, MessageID: "hidden-message", Text: "reply " + echo}},
	}
	row := encodedThreadReplay(t, records, []string{}, "hidden-").Turns[0]
	if !strings.HasPrefix(row.Prompt, "inspect ") || len(row.Blocks) != 2 || !strings.HasPrefix(row.Blocks[0].Text, "read ") || !strings.HasPrefix(row.Blocks[1].Text, "reply ") {
		t.Fatal("lost safe text around identities")
	}
}

func TestThreadFrameIdentityPolicy(t *testing.T) {
	s := Server{actKey: []byte("fixture")}
	records := []vm.ThreadRecord{{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: "hello"}, State: vm.ThreadRunning}}
	for i := 1; i < threadIdentityLimit; i++ {
		records = append(records, vm.ThreadRecord{SessionID: "sample-session", Seq: uint64(i + 1), Event: ct.Event{Kind: ct.EventSession, SessionID: "native-" + strconv.Itoa(i)}})
	}
	if got := s.threadForFrame("sample-session", records, []string{}); got == nil || !got.Available {
		t.Fatal("valid replay at identity limit refused")
	}
	for _, id := range []string{"native-overflow", "invalid\nidentity", strings.Repeat("x", 129)} {
		prefix := records
		if id != "native-overflow" {
			prefix = records[:1:1]
		}
		extra := vm.ThreadRecord{SessionID: "sample-session", Seq: uint64(len(prefix) + 1), Event: ct.Event{Kind: ct.EventSession, SessionID: id}}
		if s.threadForFrame("sample-session", append(prefix, extra), []string{}) != nil {
			t.Fatal("incomplete identity policy accepted")
		}
	}
}
