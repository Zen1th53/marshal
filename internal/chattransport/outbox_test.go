package chattransport

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOutboxRejectsMalformedOrUnversionedState(t *testing.T) {
	for _, data := range []string{`{`, `null`, `{}`, `{"Version":2}`, `{"Version":1,"Pending":{"Text":"lost ID"}}`} {
		path := filepath.Join(t.TempDir(), "outbox.json")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenOutbox(path); err == nil {
			t.Fatalf("accepted invalid state: %s", data)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != data {
			t.Fatal("invalid intent overwritten")
		}
	}
}

// A message of an earlier version is read with its whole file, settled once and
// not lost by a second message.
func TestOutboxOfAnEarlierVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.json")
	const old = `{"Version":1,"Pending":{"ID":"two","Text":"hello","Owner":true},"Completed":["one"],"Abandoned":[{"ID":"zero","Text":"old"}]}`
	if err := os.WriteFile(path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	o, err := OpenOutbox(path)
	if err != nil {
		t.Fatal(err)
	}
	if p := o.Pending(); p == nil || *p != (Turn{ID: "two", Text: "hello", Owner: true}) {
		t.Fatalf("pending %+v", p)
	}
	if err := o.Save(NewTurn("another")); !errors.Is(err, ErrRefused) {
		t.Fatalf("a second message: %v", err)
	}
	if o.Resolve("one") == nil || o.Resolve("two") != nil || o.Pending() != nil {
		t.Fatal("not settled by its own ID alone")
	}
	if err := o.Save(Turn{ID: "one", Text: "hello"}); err != nil || o.Pending() != nil {
		t.Fatalf("a settled message is open again: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != `{"Version":1,"Pending":null,"Completed":["one","two"],"Abandoned":[{"ID":"zero","Text":"old"}]}` {
		t.Fatalf("the file has %s, %v", after, err)
	}
}

func TestVersionedFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/claude-v1.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var parser claudeParser
	var events []Event
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		events = append(events, parser.parse([]byte(line))...)
	}
	if len(events) < 3 || events[0].Kind != EventSession || events[len(events)-1].Kind != EventResult {
		t.Fatalf("fixture: %+v", events)
	}
	if !slices.ContainsFunc(events, func(e Event) bool { return e.Kind == EventText && e.Text == "Hello" }) {
		t.Fatal("missing fixture reply")
	}
}

func TestProviderRejectionIncludesDiagnostics(t *testing.T) {
	r := ExecRunner{}
	p, err := r.Start(t.Context(), "/bin/sh", "", []string{"-c", "printf 'invalid option: provider rejected input' >&2; exit 2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Wait()
	if err == nil || !strings.Contains(err.Error(), "provider rejected input") {
		t.Fatalf("missing rejection reason: %v", err)
	}
}

func TestClaudeWireAndReplyTurnID(t *testing.T) {
	c, _, p := startClaude(t, "")
	turn := NewTurn("hello")
	if err := c.Send(t.Context(), turn); err != nil {
		t.Fatal(err)
	}
	wire := p.readTurn(t)
	if !strings.Contains(wire, `"uuid":"`+turn.ID+`"`) {
		t.Fatal("missing wire ID", wire)
	}
	p.emit(t, `{"type":"assistant","message":{"id":"reply","content":[{"type":"text","text":"hello"}]}}`, `{"type":"result","subtype":"success"}`)
	for i := 0; i < 2; i++ {
		select {
		case e := <-c.Events():
			if e.TurnID != turn.ID {
				t.Fatalf("reply ID: %+v", e)
			}
		case <-time.After(time.Second):
			t.Fatal("missing correlated event")
		}
	}
}

func TestClaudeExitDuringPendingTurnIsFailure(t *testing.T) {
	c, _, p := startClaude(t, "")
	turn := NewTurn("hello")
	if err := c.Send(t.Context(), turn); err != nil {
		t.Fatal(err)
	}
	p.readTurn(t)
	p.exit()
	event := next(t, c.Events())
	if event.Kind != EventExit || !event.IsError || event.TurnID != turn.ID {
		t.Fatalf("incomplete turn did not fail: %+v", event)
	}
}
