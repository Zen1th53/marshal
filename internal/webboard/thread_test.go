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
	private := "keep hidden\u202e-value --password hidden-flag /home/hidden-owner/notes hidden-name@example.invalid"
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
		return s.mapThread(source, snap, []string{"hidden-value", "x "}, nil, nil)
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
	got := s.mapThread("a", snap, []string{}, nil, nil)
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

// The conversation hides what the terminal's conversation hides: known
// secrets, credentials, private addresses and home folders. Nothing else.
func TestThreadFrameMasksOnlySecrets(t *testing.T) {
	replay := func(t *testing.T, text string, known []string, forbidden ...string) []string {
		t.Helper()
		row := encodedThreadReplay(t, []vm.ThreadRecord{
			{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: text}, State: vm.ThreadRunning},
			{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: "sample-message", Text: text}},
			{SessionID: "sample-session", Seq: 3, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventResult}},
		}, known, forbidden...).Turns[0]
		if len(row.Blocks) != 1 {
			t.Fatal("missing reply")
		}
		return []string{row.Prompt, row.Blocks[0].Text}
	}
	for _, text := range []string{
		"/marshal settings",
		"Type /marshal plan or /marshal tasks.",
		"I cannot write /private/tmp/x/outside.txt from here.",
		"Changed reef.py, docs/console.md and ./tools/check.sh.",
		`test "$(python3 -B reef.py 10)" = "10/3"`,
		"`go test ./internal/... -run 'A/B'` passed",
		"read `/tmp/Quarterly Report.pdf` and 'C:\\Quarterly Report.pdf'",
		"See https://example.com/docs/page?x=1 and/or ask.",
		"1/2 of the token budget, a password field and 24/7 support",
		"--- a/reef.py\n+++ b/reef.py\n@@ -1 +1 @@\n-print(1/2)\n+print(1/3)",
	} {
		t.Run("shown", func(t *testing.T) {
			for _, got := range replay(t, text, []string{"amber-violet"}) {
				if got != text {
					t.Errorf("changed ordinary text\n got %q\nwant %q", got, text)
				}
			}
		})
	}
	for _, tc := range []struct{ name, text, hidden string }{
		{"known secret", "the key amber-violet stays", "amber"},
		{"known secret in a path", "see /srv/amber-violet/config now", "amber"},
		{"flag", "run --password crimson now", "crimson"},
		{"flag path", "run --token /srv/crimson now", "crimson"},
		{"assignment", "API_KEY=crimson-4821-crimson-4821 go", "crimson"},
		{"bearer", "Authorization: Bearer crimson-4821-crimson", "crimson"},
		{"address credentials", "clone https://owner:crimson-4821@example.com/x.git now", "crimson"},
		{"Board link", "open http://127.0.0.1:7777/?t=" + strings.Repeat("Ab3_", 10) + "xyz now", "Ab3_Ab3_"},
		{"provider key", "use sk-ant-api03-" + strings.Repeat("Ab3d", 12) + " now", "Ab3dAb3d"},
		{"home folder", "saved /home/crimson/notes.txt now", "/home/crimson"},
		{"macOS home folder", "saved /Users/crimson/notes.txt now", "/Users/crimson"},
		{"e-mail", "write to crimson.owner@example.invalid now", "crimson.owner"},
	} {
		t.Run(tc.name, func(t *testing.T) { replay(t, tc.text, []string{"amber-violet"}, tc.hidden) })
	}
}

// A running reply often ends in the first letter of a provider's id. That
// letter stays. A longer piece of an id, or any piece of a secret, does not.
func TestThreadFrameRunningReplyKeepsItsLastWord(t *testing.T) {
	for text, want := range map[string]string{
		"the new program": "the new program",
		"done msg_019":    "done [redacted]",
		"key zeb":         "key [redacted]",
		"key z":           "key [redacted]",
	} {
		row := encodedThreadReplay(t, []vm.ThreadRecord{
			{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: "go"}, State: vm.ThreadRunning},
			{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventTextDelta, MessageID: "msg_0198237465", Text: text}},
		}, []string{"zebra-violet"}).Turns[0]
		if len(row.Blocks) != 1 || row.Blocks[0].Text != want {
			t.Errorf("%q: %+v, want %q", text, row.Blocks, want)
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

func TestThreadFrameSplitPrivateText(t *testing.T) {
	const session, turn = "sample-session", "sample-turn"
	for _, tc := range []struct {
		name, left, right string
		tool              bool
		hidden            []string
	}{
		{"flag", "--password ", "violet", false, []string{"violet"}},
		{"quoted-flag", `--password "amber `, `violet indigo"`, false, []string{"amber", "violet", "indigo"}},
		{"single-quoted-flag", "--token 'amber ", "violet indigo'", true, []string{"amber", "violet", "indigo"}},
		{"closed-flag", "--token 'amber'", " ordinary words", false, []string{"amber"}},
		{"basic-scheme", "Authorization: Ba", "sic amber-violet", true, []string{"amber", "violet"}},
		{"flag-name", "--api-", "key \"amber violet\"", true, []string{"amber", "violet"}},
		{"flag-value", "--password amber", "violet", false, []string{"amber", "violet"}},
		{"authorization", "Authorization: Bea", "rer amber-violet", false, []string{"amber", "violet"}},
		{"authorization-value", "Authorization: Basic amber", "violet", true, []string{"amber", "violet"}},
		{"board", "?t=" + strings.Repeat("a", 19), strings.Repeat("b", 24), false, []string{"aaaaaaaa", "bbbbbbbb"}},
		{"home", "/home/cri", "mson/notes", false, []string{"crimson", "mson"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records := []vm.ThreadRecord{
				{SessionID: session, Seq: 1, Turn: ct.Turn{Owner: true, ID: turn, Text: "inspect"}, State: vm.ThreadRunning},
				{SessionID: session, Seq: 2, Event: ct.Event{TurnID: turn, Kind: ct.EventText, MessageID: "sample-message", Text: "before " + tc.left}},
			}
			if tc.tool {
				records = append(records, vm.ThreadRecord{SessionID: session, Seq: 3, Event: ct.Event{TurnID: turn, Kind: ct.EventToolUse, ToolID: "sample-tool", ToolName: "Read"}})
			}
			n := len(records)
			records = append(records,
				vm.ThreadRecord{SessionID: session, Seq: uint64(n + 1), Event: ct.Event{TurnID: turn, Kind: ct.EventText, MessageID: "sample-message", Text: tc.right + " after"}},
				vm.ThreadRecord{SessionID: session, Seq: uint64(n + 2), Event: ct.Event{TurnID: turn, Kind: ct.EventResult}},
			)
			first := encodedThreadReplay(t, records[:n], []string{}, tc.hidden...).Turns[0].Blocks
			if len(first) != n-1 {
				t.Fatal("missing prefix rows")
			}
			for _, replay := range [][]vm.ThreadRecord{records[:n+1], records} {
				blocks := encodedThreadReplay(t, replay, []string{}, tc.hidden...).Turns[0].Blocks
				if len(blocks) != n || !strings.HasPrefix(blocks[0].Text, "before ") || !strings.HasSuffix(blocks[n-1].Text, " after") {
					t.Fatal("lost rows or surrounding prose")
				}
				if tc.name == "closed-flag" && blocks[n-1].Text != " ordinary words after" {
					t.Fatal("closed value swallowed ordinary prose")
				}
				if tc.tool && (blocks[1].Kind != "tool_use" || blocks[1].Text != "Read") {
					t.Fatal("changed intervening tool")
				}
				for i, b := range first {
					if b.ID == "" || b.ID != blocks[i].ID {
						t.Fatal("changed replay key")
					}
				}
				first = blocks
			}
		})
	}
}

func TestThreadFrameGeneratedKeysPreserveProse(t *testing.T) {
	records := []vm.ThreadRecord{
		{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: "run test1"}, State: vm.ThreadRunning},
		{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventTextDelta, MessageID: "sample-message", Text: "test1 result"}},
	}
	row := encodedThreadReplay(t, records, []string{}, "sample-").Turns[0]
	if row.Prompt != "run test1" || len(row.Blocks) != 1 || row.Blocks[0].State != "streaming" || row.Blocks[0].Text != "test1 result" {
		t.Fatal("generated key changed ordinary prose")
	}
}

func TestThreadFrameOverlappingCredential(t *testing.T) {
	records := []vm.ThreadRecord{
		{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: "inspect"}, State: vm.ThreadRunning},
		{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: "sample-message", Text: "before --password "}},
		{SessionID: "sample-session", Seq: 3, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: "sample-message", Text: "amber violet after"}},
	}
	row := encodedThreadReplay(t, records, []string{"amber violet"}, "amber", "violet").Turns[0]
	if len(row.Blocks) != 2 || !strings.HasSuffix(row.Blocks[1].Text, " after") {
		t.Fatal("lost prose after overlapping masks")
	}
}

func TestThreadFramePlaceholderContinuation(t *testing.T) {
	const session, turn = "sample-session", "sample-turn"
	records := []vm.ThreadRecord{
		{SessionID: session, Seq: 1, Turn: ct.Turn{Owner: true, ID: turn, Text: "inspect"}, State: vm.ThreadRunning},
	}
	add := func(kind ct.EventKind, text string) {
		records = append(records, vm.ThreadRecord{SessionID: session, Seq: records[len(records)-1].Seq + 1,
			Event: ct.Event{TurnID: turn, Kind: kind, MessageID: "sample-message", Text: text}})
	}
	add(ct.EventTextDelta, "draft")
	add(ct.EventText, `before --password "amber `)
	records = append(records, records[2])
	add(ct.EventText, "violet ")
	add(ct.EventTextDelta, "indigo jade")
	add(ct.EventText, `indigo jade" after`)
	var first []ThreadBlock
	for _, replay := range [][]vm.ThreadRecord{records[:6], records} {
		blocks := encodedThreadReplay(t, replay, []string{}, "draft", "amber", "violet", "indigo", "jade").Turns[0].Blocks
		if len(blocks) != 3 || !strings.HasPrefix(blocks[0].Text, "before ") {
			t.Fatal("lost surrounding prose or blocks")
		}
		for i, b := range first {
			if b.ID == "" || b.ID != blocks[i].ID {
				t.Fatal("streaming key changed")
			}
		}
		first = blocks
	}
	if !strings.HasSuffix(first[2].Text, " after") {
		t.Fatal("lost prose after closing quote")
	}
}

func TestThreadFrameOriginalOverlap(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		known         []string
	}{
		{"known", "sample-message", []string{"amber violet"}},
		{"identity", "amber violet", []string{}},
		{"both", "violet indigo", []string{"amber violet"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := "before --password amber violet"
			hidden := []string{"amber", "violet"}
			if tc.name == "both" {
				value += " indigo"
				hidden = append(hidden, "indigo")
			}
			value += " after"
			records := []vm.ThreadRecord{
				{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: value}, State: vm.ThreadRunning},
				{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventTextDelta, MessageID: tc.message, Text: value}},
				{SessionID: "sample-session", Seq: 3, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: tc.message, Text: value}},
				{SessionID: "sample-session", Seq: 4, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventResult}},
			}
			for _, replay := range [][]vm.ThreadRecord{records[:2], records} {
				row := encodedThreadReplay(t, replay, tc.known, hidden...).Turns[0]
				if len(row.Blocks) != 1 {
					t.Fatal("missing reply")
				}
				for _, field := range []string{row.Prompt, row.Blocks[0].Text} {
					if !strings.HasPrefix(field, "before ") || !strings.HasSuffix(field, " after") {
						t.Fatal("lost text around overlapping values")
					}
				}
			}
		})
	}
}

func TestThreadFrameInterleavedMessages(t *testing.T) {
	const session, turn = "sample-session", "sample-turn"
	for _, tc := range []struct {
		name, left, right string
	}{
		{"literal", "amber-", "violet"},
		{"quoted", "--password 'amber ", "violet'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records := []vm.ThreadRecord{
				{SessionID: session, Seq: 1, Turn: ct.Turn{Owner: true, ID: turn, Text: "inspect"}, State: vm.ThreadRunning},
				{SessionID: session, Seq: 2, Event: ct.Event{TurnID: turn, Kind: ct.EventText, MessageID: "first-message", Text: "before " + tc.left}},
				{SessionID: session, Seq: 3, Event: ct.Event{TurnID: turn, Kind: ct.EventText, MessageID: "other-message", Text: "independent reply"}},
				{SessionID: session, Seq: 4, Event: ct.Event{TurnID: turn, Kind: ct.EventToolUse, ToolID: "sample-tool", ToolName: "Read"}},
				{SessionID: session, Seq: 5, Event: ct.Event{TurnID: turn, Kind: ct.EventTextDelta, MessageID: "first-message", Text: tc.right[:5]}},
				{SessionID: session, Seq: 6, Event: ct.Event{TurnID: turn, Kind: ct.EventTextDelta, MessageID: "first-message", Text: tc.right[5:] + " draft"}},
				{SessionID: session, Seq: 7, Event: ct.Event{TurnID: turn, Kind: ct.EventText, MessageID: "first-message", Text: tc.right + " after"}},
				{SessionID: session, Seq: 8, Event: ct.Event{TurnID: turn, Kind: ct.EventResult}},
			}
			var first []ThreadBlock
			for _, n := range []int{4, 5, 6, 8} {
				blocks := encodedThreadReplay(t, records[:n], []string{"amber-violet"}, "amber", "viole").Turns[0].Blocks
				if len(blocks) != min(n-1, 4) || !strings.HasPrefix(blocks[0].Text, "before ") || blocks[1].Text != "independent reply" || blocks[2].Text != "Read" {
					t.Fatal("changed intervening content or order")
				}
				for i, b := range first {
					if b.ID == "" || b.ID != blocks[i].ID {
						t.Fatal("unstable block key")
					}
				}
				first = blocks
			}
			if first[3].State != "complete" || !strings.HasSuffix(first[3].Text, " after") || strings.Contains(first[3].Text, "draft") {
				t.Fatal("lost final replacement or closing delimiter")
			}
		})
	}
}

func TestThreadFrameWholeAnswerAndToolName(t *testing.T) {
	const tool = "mcp__marshal__marshal_project_contract_inventory"
	answer := strings.Repeat("some words of a long answer\n", 300) + "the end"
	records := []vm.ThreadRecord{
		{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: "inspect"}, State: vm.ThreadRunning},
		{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventToolUse, ToolID: "sample-tool", ToolName: tool}},
		{SessionID: "sample-session", Seq: 3, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: "sample-message", Text: answer}},
	}
	got := encodedThreadReplay(t, records, []string{"amber-violet"})
	if b := got.Turns[0].Blocks; got.Truncated || len(b) != 2 || b[0].Text != tool || b[1].Text != answer {
		t.Fatalf("%+v", b)
	}
}

func TestThreadFrameClippedBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		known         []string
	}{
		{"known", "sample-message", []string{"amber-violet"}},
		{"identity", "amber-violet", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := strings.Repeat("x", threadTextBytes)
			records := []vm.ThreadRecord{
				{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: "inspect"}, State: vm.ThreadRunning},
				{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: tc.message, Text: prefix + "amber-"}},
				{SessionID: "sample-session", Seq: 3, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: tc.message, Text: "violet after"}},
				{SessionID: "sample-session", Seq: 4, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventResult}},
			}
			got := encodedThreadReplay(t, records, tc.known, "amber", "violet")
			blocks := got.Turns[0].Blocks
			if !got.Truncated || len(blocks) != 2 || blocks[0].Text != prefix || !strings.HasSuffix(blocks[1].Text, " after") {
				t.Fatal("lost verified text at display limit")
			}
			records[1].Event.Text = strings.Repeat("x", threadContextBytes) + "amber-"
			if !encodedThreadReplay(t, records, tc.known, "amber", "violet").Truncated {
				t.Fatal("unreported detection overflow")
			}
		})
	}
}

func TestThreadFrameContractionsAroundPaths(t *testing.T) {
	for _, path := range []string{"/tmp/example", "'/tmp/example private file'", "'C:\\example private file'"} {
		value := "don't inspect " + path + " until tomorrow, we'll wait"
		records := []vm.ThreadRecord{
			{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: value}, State: vm.ThreadRunning},
			{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: "sample-message", Text: value}},
		}
		row := encodedThreadReplay(t, records, []string{}).Turns[0]
		if len(row.Blocks) != 1 {
			t.Fatal("missing reply")
		}
		for _, field := range []string{row.Prompt, row.Blocks[0].Text} {
			if field != value {
				t.Fatal("apostrophe swallowed surrounding instructions")
			}
		}
	}
}

func TestThreadFrameBetweenQuotedValues(t *testing.T) {
	const value = `before --password "amber" keep this --token "violet" after`
	records := []vm.ThreadRecord{
		{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: value}, State: vm.ThreadRunning},
		{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: "sample-message", Text: value}},
	}
	row := encodedThreadReplay(t, records, []string{}, "amber", "violet").Turns[0]
	if len(row.Blocks) != 1 {
		t.Fatal("missing reply")
	}
	for _, field := range []string{row.Prompt, row.Blocks[0].Text} {
		if !strings.HasPrefix(field, "before ") || !strings.Contains(field, " keep this ") || !strings.HasSuffix(field, " after") {
			t.Fatal("lost safe prose between quoted values")
		}
	}
}

func TestThreadFrameUnverifiedContinuation(t *testing.T) {
	records := []vm.ThreadRecord{
		{SessionID: "sample-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "sample-turn", Text: "inspect"}, State: vm.ThreadRunning},
		{SessionID: "sample-session", Seq: 2, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventText, MessageID: "sample-message", Text: "before amber-"}},
		{SessionID: "sample-session", Seq: 3, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventTextDelta, MessageID: "sample-message", Text: "viole"}},
		{SessionID: "sample-session", Seq: 4, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventResult}},
		{SessionID: "sample-session", Seq: 5, Event: ct.Event{TurnID: "sample-turn", Kind: ct.EventTextDelta, MessageID: "sample-message", Text: "unverified"}},
	}
	for _, n := range []int{4, 5} {
		got := encodedThreadReplay(t, records[:n], []string{"amber-violet"}, "amber", "viole", "unverified")
		blocks := got.Turns[0].Blocks
		if got.Resync != (n == 5) || len(blocks) != 2 || blocks[1].State != "unavailable" {
			t.Fatal("changed replay validation or provisional state")
		}
	}
}
