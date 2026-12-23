package acp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

func TestOtherOutputIsSkippedAndUnknownRequestsAreRefused(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	p := a.current()
	for _, line := range []string{
		"Debugger attached.", "", "[1,2]", `"text"`, `{"cut":`, `{}`,
		`{"jsonrpc":"2.0","id":999,"result":{"stopReason":"end_turn"}}`,     // no such request
		`{"jsonrpc":"2.0","id":"1","result":{"stopReason":"end_turn"}}`,     // not our kind of ID
		`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`,           // answered already
		`{"jsonrpc":"2.0","method":"session/update","params":{"update":7}}`, // unreadable
		`{"jsonrpc":"2.0","method":"_vendor/news","params":{}}`,
	} {
		p.raw(line)
	}
	for i, request := range []string{
		`"method":"fs/read_text_file","params":{"sessionId":"new-session","path":"/etc/passwd"}`,
		`"method":"terminal/create","params":{"sessionId":"new-session","command":"id"}`,
		`"method":"session/request_permission","params":{"sessionId":"another","toolCall":{"toolCallId":"c"},"options":[]}`,
		`"method":"session/request_permission","params":{"sessionId":"new-session","toolCall":{},"options":[]}`,
	} {
		p.raw(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,%s}`, i, request))
	}
	want := []string{"!0 -32601", "!1 -32601", "!2 -32602", "!3 -32602"}
	eventually(t, "a request got no answer", func() bool { return len(a.methods()) == 3+len(want) })
	got := a.methods()[3:]
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("answers %q", got)
	}
	a.Finish()
	expect(t, s, " session", "t1 result")
}

func TestTooLargeMessageEndsTheProcess(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	a.current().raw(`{"x":"` + strings.Repeat("x", maxFrame) + `"}`)
	a.Finish() // not believed any more
	expect(t, s, " session", "t1 exit synthetic exited before completing message t1: the agent sent a message that is too large exit status 1 (error)")
}

// TestAgentThatDoesNotRead asks without reading the answers. Marshal neither
// waits for it nor collects answers without end.
func TestAgentThatDoesNotRead(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	block := make(chan struct{})
	a.mu.Lock()
	a.block = block
	a.mu.Unlock()
	if err := s.Send(timeout(t, 200*time.Millisecond), chattransport.Turn{ID: "t1", Text: "x"}, chattransport.Delivery{}); err == nil {
		t.Fatal("the blocked message was called sent")
	}
	for i := range maxUnsent + 1 {
		a.current().write(object{"id": i, "method": "fs/read_text_file"})
	}
	o := expect(t, s, " session", "t1 exit synthetic exited before completing message t1: the agent does not read the answers to its requests exit status 1 (error)")
	if o.Generation != 1 {
		t.Fatalf("generation %d", o.Generation)
	}
}

func TestPermissionRequestsAreBounded(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	for range maxAsks + 1 {
		a.current().ask(object{"toolCallId": "c1"}, onceOptions)
	}
	lastSent(t, a, fmt.Sprintf(`!"ask-%d" %d`, maxAsks+1, codeInvalidParams))
}

func TestErrorTextIsOneBoundedLine(t *testing.T) {
	var e rpcError
	if err := json.Unmarshal([]byte(`{"code":-1,"message":"a\u001b[2J\n`+strings.Repeat("b", 500)+`","data":{}}`), &e); err != nil {
		t.Fatal(err)
	}
	if text := e.Error(); strings.ContainsAny(text, "\x1b\n") || len(text) > 260 {
		t.Fatalf("%q", text)
	}
}
