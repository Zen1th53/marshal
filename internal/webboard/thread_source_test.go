package webboard

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

func sourceRecords(session, text string) []vm.ThreadRecord {
	return []vm.ThreadRecord{
		{SessionID: session, Seq: 1, Turn: ct.Turn{Owner: true, ID: "turn", Text: text}, State: vm.ThreadRunning},
		{SessionID: session, Seq: 2, Event: ct.Event{Kind: ct.EventText, TurnID: "turn", MessageID: "message", Text: "reply"}},
	}
}

// The configured replay reaches the frame an authorized page reads, and a
// server without one leaves the field off the wire.
func TestThreadSourceReachesTheBoardFrame(t *testing.T) {
	s := startTest(t, nil)
	board := func() []byte {
		t.Helper()
		s.invalidateFrame()
		r := get(t, s, http.MethodGet, "/api/board", "", s.token)
		body, err := io.ReadAll(r.Body)
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatal(r.StatusCode, err)
		}
		return body
	}
	if bytes.Contains(board(), []byte(`"thread":`)) {
		t.Fatal("a Board without a chat sent a conversation")
	}
	src, open := ThreadSource{Session: "one"}, false
	s.ConfigureThread(func() (ThreadSource, bool) { return src, open })
	if bytes.Contains(board(), []byte(`"thread":`)) {
		t.Fatal("a closed chat sent a conversation")
	}
	open = true
	var f Frame
	read := func() *Thread {
		t.Helper()
		f = Frame{}
		if err := json.Unmarshal(board(), &f); err != nil || f.Thread == nil {
			t.Fatal("no conversation in the frame", err)
		}
		return f.Thread
	}
	if got := read(); !got.Available || got.Resync || got.Truncated || got.Turns == nil || len(got.Turns) != 0 {
		t.Fatalf("an open chat without messages: %+v", got)
	}
	src = ThreadSource{Session: "two", Records: sourceRecords("two", "hello"), Version: 1, Truncated: true}
	first := read()
	if !first.Truncated || len(first.Turns) != 1 || first.Turns[0].Prompt != "hello" || first.Turns[0].Blocks[0].Text != "reply" {
		t.Fatalf("conversation: %+v", first)
	}
	// Another chat's rows are other rows, and a new secret applies at once.
	src = ThreadSource{Session: "three", Records: sourceRecords("three", "hello private-value"), Version: 1}
	other := read()
	if other.Turns[0].ID == first.Turns[0].ID || !strings.Contains(other.Turns[0].Prompt, "private-value") {
		t.Fatalf("second chat: %+v", other)
	}
	src.Secrets = []string{"private-value"}
	if got := read(); strings.Contains(got.Turns[0].Prompt, "private-value") || got.Turns[0].ID != other.Turns[0].ID {
		t.Fatalf("new secret: %+v", got)
	}
	open = false
	if bytes.Contains(board(), []byte(`"thread":`)) {
		t.Fatal("the closed chat's conversation stayed on the page")
	}
}

// A replay that cannot be masked safely shows no text, but the open chat is
// not reported as missing. A failing source does not end the process.
func TestThreadSourceFailsClosed(t *testing.T) {
	s := Server{actKey: []byte("fixture")}
	src := ThreadSource{Session: "one", Records: sourceRecords("two", "hello")}
	s.ConfigureThread(func() (ThreadSource, bool) { return src, true })
	if got := s.frameThread(); got == nil || !got.Available || !got.Truncated || len(got.Turns) != 0 {
		t.Fatalf("mismatched replay: %+v", got)
	}
	s.ConfigureThread(func() (ThreadSource, bool) { panic("source") })
	if got := s.frameThread(); got != nil {
		t.Fatalf("failed source: %+v", got)
	}
}

// A long conversation keeps its newest turns within the frame's share.
func TestThreadSourceFrameBound(t *testing.T) {
	s := Server{actKey: []byte("fixture")}
	var records []vm.ThreadRecord
	add := func(r vm.ThreadRecord) {
		r.SessionID, r.Seq = "one", uint64(len(records)+1)
		records = append(records, r)
	}
	for i := range 12 {
		id := "turn-" + strconv.Itoa(i)
		add(vm.ThreadRecord{Turn: ct.Turn{Owner: true, ID: id, Text: "question " + strconv.Itoa(i)}, State: vm.ThreadRunning})
		for j := range 12 {
			add(vm.ThreadRecord{Event: ct.Event{Kind: ct.EventText, TurnID: id, MessageID: id + "-" + strconv.Itoa(j), Text: strings.Repeat("plain words ", 300)}})
		}
		add(vm.ThreadRecord{Event: ct.Event{Kind: ct.EventResult, TurnID: id}})
	}
	s.ConfigureThread(func() (ThreadSource, bool) { return ThreadSource{Session: "one", Records: records}, true })
	got := s.frameThread()
	size := 0
	for _, turn := range got.Turns {
		size += len(turn.Prompt)
		for _, b := range turn.Blocks {
			size += len(b.Text)
		}
	}
	if !got.Available || !got.Truncated || len(got.Turns) < 2 || len(got.Turns) >= 12 || size > threadFrameBytes ||
		got.Turns[len(got.Turns)-1].Prompt != "question 11" {
		t.Fatalf("%d turns, %d bytes, truncated %v", len(got.Turns), size, got.Truncated)
	}
}
