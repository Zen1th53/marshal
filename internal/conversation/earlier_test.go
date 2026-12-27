package conversation

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNewSessionIsToldTheEarlierTurns(t *testing.T) {
	var received []string
	answer := ""
	engine := Engine{
		OpenTelling: func(context.Context, EngineChoice, func(string)) (Session, error) { return "s", nil },
		Send: func(_ context.Context, _ Session, m EngineMessage) <-chan Event {
			received = append(received, m.Text)
			out := make(chan Event, 4)
			out <- Event{Kind: Thinking, On: true, Text: "secret thought"}
			out <- Event{Kind: ActivityStep, Activity: Activity{ID: "a", Title: "Read main.go", State: ActivityDone}}
			out <- Event{Kind: TextPiece, Text: answer}
			out <- Event{Kind: Finished}
			close(out)
			return out
		},
		Cancel: func(Session) error { return nil },
		Close:  func(Session) {},
	}
	store := memoryStore()
	start := func() *Head {
		h := New()
		h.Connect(Needs{ReplayFor: allowHistory, Engine: engine, Store: store})
		return h
	}
	h, id := start(), ""
	// say sends a message and returns what the engine received for it.
	say := func(m Message, reply string) string {
		t.Helper()
		m.Conversation, answer = id, reply
		var last Event
		events := h.Take(context.Background(), m)
		for ev, open := next(t, events); open; ev, open = next(t, events) {
			last = ev
		}
		if last.Kind != Finished {
			t.Fatalf("last event: %+v", last)
		}
		id = last.Conversation
		return received[len(received)-1]
	}

	say(Message{Text: "First question"}, "First answer")
	say(Message{Files: []File{{Path: "/p/plan.txt"}}}, "Second answer")
	h.Close()
	h = start() // Marshal is started again

	got := say(Message{Text: "Third question"}, "Third answer")
	rest := got
	for _, want := range []string{
		"You are the Marshal", "The user said:\nFirst question", "The Marshal replied:\nFirst answer",
		"The user said:\n[attached file: /p/plan.txt]", "The Marshal replied:\nSecond answer",
		"The user's message:\n\nThird question",
	} {
		_, after, found := strings.Cut(rest, want)
		if !found {
			t.Fatalf("%q is missing or in the wrong place in:\n%s", want, got)
		}
		rest = after
	}
	if rest != "" || strings.Count(got, "Third question") != 1 ||
		strings.Contains(got, "secret thought") || strings.Contains(got, "main.go") || strings.Contains(got, "left out") {
		t.Fatalf("the engine received:\n%s", got)
	}
	if c, err := h.Open(id); err != nil || len(c.Turns) != 3 || c.Turns[2].Text != "Third question" {
		t.Fatalf("saved: %+v %v", c, err)
	}
	if got := say(Message{Text: "Fourth"}, "ok"); !strings.HasSuffix(got, "\n\nThe user's message:\n\nFourth") || strings.Contains(got, "Third") {
		t.Fatalf("the same session was told again:\n%s", got)
	}

	// A long conversation, then another model: the middle is left out.
	for i := range 10 {
		say(Message{Text: fmt.Sprintf("Long %d.", i)}, strings.Repeat("ў", 20_000))
	}
	const omitted = "[The middle of the conversation was left out here.]"
	told := func(got string) string {
		t.Helper()
		_, got, _ = strings.Cut(got, "choose.\n\n")
		got, _, found := strings.Cut(got, "\n\nAnswer in the language of ")
		if n := utf8.RuneCountInString(got); !found || n > 96_000 || n < 80_000 || !utf8.ValidString(got) {
			t.Fatalf("%d characters of earlier turns", n)
		}
		return got
	}
	got = told(say(Message{Text: "Go on", Model: "other"}, strings.Repeat("ж", 160_000)))
	first, recent, _ := strings.Cut(got, omitted)
	if !strings.Contains(first, "First question") || strings.Contains(first, "First answer") ||
		strings.Contains(got, "Long 2.") || strings.Count(got, omitted) != 1 ||
		!strings.Contains(recent, "Long 8.") || !strings.Contains(recent, "Long 9.") {
		t.Fatalf("cut wrongly: %.300s", got)
	}
	// One turn that is too long by itself is told in part.
	got = told(say(Message{Text: "And now", Model: "third"}, "ok"))
	if !strings.Contains(got, "First question") || !strings.Contains(got, "Go on") || !strings.Contains(got, "жж") {
		t.Fatalf("cut wrongly: %.300s", got)
	}
}
