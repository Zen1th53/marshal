package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// The Board keeps the final prose of the Marshal's last turn: never a tool
// call or a tool's output, never a proposal line, never a secret.
func TestNoteMarshalSaid(t *testing.T) {
	w := &Workspace{}
	var b vm.Board
	w.collectV2MarshalSays(&b)
	if b.MarshalSays != (vm.MarshalSays{}) {
		t.Fatalf("nothing said yet: %+v", b.MarshalSays)
	}
	at := time.Date(2026, 11, 20, 19, 27, 0, 0, time.UTC)
	key := "sk-ant-api03-" + strings.Repeat("Zx9Qw3Er7Ty", 6)
	w.noteMarshalSaid(importer.SessionTranscript{Messages: []importer.Message{
		{Role: "user", Content: "build the review fixes"},
		{Role: "assistant", Content: "Reading the plan first."},
		{Role: "assistant", Kind: importer.MessageKindToolUse, Content: `{"cmd":"cat secrets.env"}`},
		{Role: "user", Kind: importer.MessageKindToolResult, Content: "TOKEN=" + key},
		{Role: "assistant", Timestamp: at, Content: "MARSHAL_PROPOSAL {\"kind\":\"retry\"}\nThe key " + key + " is set. Shall I start?"},
		{Role: "assistant", Kind: importer.MessageKindToolUse, Content: "tool call after the prose"},
	}})
	w.collectV2MarshalSays(&b)
	m := b.MarshalSays
	if !m.At.Equal(at) || m.Answered || !strings.HasPrefix(m.Text, "The key ") || !strings.HasSuffix(m.Text, "Shall I start?") {
		t.Fatalf("last turn: %+v", m)
	}
	for _, bad := range []string{key, "Zx9Qw3Er7Ty", "MARSHAL_PROPOSAL", "cat secrets", "tool call"} {
		if strings.Contains(m.Text, bad) {
			t.Errorf("kept %q: %q", bad, m.Text)
		}
	}
	// A batch with only tool traffic keeps what was said; the owner's
	// reply marks it answered.
	w.noteMarshalSaid(importer.SessionTranscript{Messages: []importer.Message{{Role: "user", Kind: importer.MessageKindToolResult, Content: "ok"}}})
	w.collectV2MarshalSays(&b)
	if b.MarshalSays.Answered || b.MarshalSays.Text != m.Text {
		t.Fatalf("tool output changed the turn: %+v", b.MarshalSays)
	}
	w.noteMarshalSaid(importer.SessionTranscript{Messages: []importer.Message{{Role: "user", Content: "yes, start"}}})
	w.collectV2MarshalSays(&b)
	if !b.MarshalSays.Answered || b.MarshalSays.Text != m.Text {
		t.Fatalf("answered: %+v", b.MarshalSays)
	}
	// Polling the same history again moves neither its time nor its
	// answered state; a new text segment (the native chat's) starts over.
	w.noteMarshalSaid(importer.SessionTranscript{Messages: []importer.Message{
		{Role: "assistant", Content: "MARSHAL_PROPOSAL {\"kind\":\"retry\"}\nThe key " + key + " is set. Shall I start?"}}})
	w.collectV2MarshalSays(&b)
	if !b.MarshalSays.Answered || !b.MarshalSays.At.Equal(at) {
		t.Fatalf("a re-read moved the turn: %+v", b.MarshalSays)
	}
	w.noteMarshalText("Started. Nothing needs you now.", time.Time{})
	w.collectV2MarshalSays(&b)
	if b.MarshalSays.Answered || b.MarshalSays.Text != "Started. Nothing needs you now." || b.MarshalSays.At.IsZero() {
		t.Fatalf("new text: %+v", b.MarshalSays)
	}
}

// The native chat's "asked you" reads the last line of the Marshal's turn:
// a question mark mid-text is not a question to the owner.
func TestEndsWithQuestion(t *testing.T) {
	for text, want := range map[string]bool{
		"Should I retry it from scratch?":             true,
		"Two changes.\n**Shall I merge?**":            true,
		"Is it? No, it is done.":                      false,
		strings.Repeat("words ", 300) + "\nAll good?": true,
		"": false,
	} {
		if got := endsWithQuestion(text); got != want {
			t.Errorf("endsWithQuestion(%.30q) = %v", text, got)
		}
	}
}

// A conversation that is shown again keeps its open question; only what the
// owner wrote after it answers it.
func TestHistoryShownAgainKeepsTheQuestion(t *testing.T) {
	at := time.Now().Add(-time.Hour)
	said := func(minute int, role chat.Role, text string) chat.Entry {
		return chat.Entry{Role: role, Text: text, At: at.Add(time.Duration(minute) * time.Minute)}
	}
	asked := []chat.Entry{said(0, chat.You, "hello"), said(1, chat.Marshal, "Good day."), said(2, chat.You, "build it"), said(3, chat.Marshal, "Which colour?")}
	w := &Workspace{}
	for _, c := range []struct {
		name     string
		history  []chat.Entry
		text     string
		answered bool
	}{
		{"first", asked, "Which colour?", false},
		{"shown again", asked, "Which colour?", false},
		{"answered", append(asked[:4:4], said(4, chat.You, "blue")), "Which colour?", true},
		{"the answer did not arrive", asked, "Which colour?", false},
		{"nothing to read", nil, "Which colour?", false},
	} {
		w.noteMarshalHistory(c.history)
		if s := w.marshalSaid.Load(); s == nil || s.text != c.text || s.answered != c.answered {
			t.Errorf("%s: %+v", c.name, s)
		}
	}
	// This was said while the older history was read.
	w.noteMarshalText("Which size?", time.Now())
	w.noteMarshalHistory(append(asked[:4:4], said(4, chat.You, "blue")))
	if s := w.marshalSaid.Load(); s.text != "Which size?" || s.answered {
		t.Errorf("a newer question: %+v", s)
	}
}
