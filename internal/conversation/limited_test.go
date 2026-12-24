package conversation

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLimitAsksInsideTheTurn(t *testing.T) {
	s := newStage()
	var opened []string
	s.Open = func(_ context.Context, c EngineChoice) (Session, error) {
		opened = append(opened, c.Engine+"/"+c.Model)
		return c.Engine, nil
	}
	h := New()
	h.spare, h.look = time.Millisecond, 5*time.Millisecond
	h.Connect(Needs{Engine: s.Engine, Store: memoryStore(), OtherEngines: func(from string) []OtherEngine {
		if from != "a" {
			return nil
		}
		return []OtherEngine{{ID: "b", Title: "Engine B"}}
	}})
	refuse := func(in time.Duration) {
		l := &Limit{}
		if in != 0 {
			l.Until = time.Now().Add(in)
		}
		s.ends <- Event{Kind: Failed, Text: "The limit is reached.", Limit: l, Facts: Facts{Engine: "Engine A"}}
	}
	id := ""
	// ask sends a message that is refused, and returns the stream and the question.
	ask := func(m Message, in time.Duration) (<-chan Event, Question) {
		t.Helper()
		m.Conversation = id
		events := h.Take(context.Background(), m)
		refuse(in)
		all := until(t, events, Asked)
		id = all[0].Conversation
		return events, all[len(all)-1].Question
	}
	choices := func(q Question) string {
		var ids []string
		for _, c := range q.Choices {
			ids = append(ids, c.ID)
		}
		return strings.Join(ids, " ")
	}

	// The reset is not known: it asks again when the limit is still reached.
	events, q := ask(Message{Text: "one", Engine: "a", Model: "a1"}, 0)
	if choices(q) != "engine:b now stop" || !strings.Contains(q.Text, "not known") {
		t.Fatalf("question: %+v", q)
	}
	must(t, h.Answer(id, q.ID, "now"))
	refuse(300 * time.Millisecond)
	all := until(t, events, Asked)
	if q = all[len(all)-1].Question; choices(q) != "engine:b wait now stop" {
		t.Fatalf("question: %+v", q)
	}
	must(t, h.Answer(id, q.ID, "wait"))
	until(t, events, Progress)
	if len(s.received()) != 2 {
		t.Fatal("the message did not wait")
	}
	eventually(t, "the message goes out after the reset", func() bool { return len(s.received()) == 3 })
	s.ends <- Event{Kind: Finished}
	rest(t, events)

	// Another engine takes over, and so does what waits.
	events, q = ask(Message{Text: "two"}, time.Hour)
	_, err := h.Queue(Message{Conversation: id, Text: "three", Engine: "a", Model: "a1"})
	must(t, err)
	must(t, h.Answer(id, q.ID, "engine:b"))
	s.ends <- Event{Kind: Finished}
	all = rest(t, events)
	if !slices.ContainsFunc(all, func(e Event) bool { return e.Kind == Note && strings.Contains(e.Text, "after Engine A") }) {
		t.Fatalf("nothing says who took over: %+v", all)
	}
	s.ends <- Event{Kind: Finished}
	eventually(t, "what waited goes out", func() bool { c, _ := h.Open(id); return len(c.Turns) == 3 && c.Turns[2].State == TurnFinished })
	c, err := h.Open(id)
	must(t, err)
	if !slices.Equal(opened, []string{"a/a1", "b/"}) || c.Turns[1].Engine != "b" || c.Turns[2].Engine != "b" ||
		len(c.Turns[0].Reply) != 2 || c.Turns[0].Reply[1].Question.Answer != "wait" {
		t.Fatalf("opened %v, saved %+v", opened, c.Turns)
	}

	// Nobody answers: what waits goes out after the reset, the refused one does not.
	before := len(s.received())
	events, _ = ask(Message{Text: "four"}, 20*time.Millisecond)
	_, err = h.Queue(Message{Conversation: id, Text: "five"})
	must(t, err)
	if all = rest(t, events); all[len(all)-1].Kind != Failed || all[len(all)-1].Text != "The limit is reached." {
		t.Fatalf("the end: %+v", all)
	}
	s.ends <- Event{Kind: Finished}
	if got := s.received()[before:]; !slices.Equal(got, []string{"four", "five"}) {
		t.Fatalf("sent: %v", got)
	}

	// Marshal closes during the wait: the message is offered again.
	eventually(t, "it is free", func() bool { _, runs := h.Follow(context.Background(), id); return !runs })
	_, q = ask(Message{Text: "six"}, time.Hour)
	must(t, h.Answer(id, q.ID, "wait"))
	h.Close()
	c, err = h.Open(id)
	must(t, err)
	if last := c.Turns[len(c.Turns)-1]; !last.CutOff || last.State != TurnStopped {
		t.Fatalf("after closing: %+v", last)
	}
}

func TestAPartOfAReplyIsNotDoneTwice(t *testing.T) {
	var received []string
	h := connected(Needs{Store: memoryStore(), Engine: Engine{
		Open: func(context.Context, EngineChoice) (Session, error) { return "s", nil },
		Send: func(_ context.Context, _ Session, m EngineMessage) <-chan Event {
			received = append(received, m.Text)
			out := make(chan Event, 3)
			if len(received) == 1 {
				out <- Event{Kind: TextPiece, Text: "Half of it"}
				out <- Event{Kind: ActivityStep, Activity: Activity{ID: "a", Title: "Change main.go", State: ActivityDone, Output: "ok"}}
				out <- Event{Kind: Failed, Text: "Limit.", Limit: &Limit{}}
			} else {
				out <- Event{Kind: Finished}
			}
			close(out)
			return out
		},
		Close: func(Session) {},
	}})
	events := h.Take(context.Background(), Message{Text: "Do it"})
	all := until(t, events, Asked)
	must(t, h.Answer(all[0].Conversation, all[len(all)-1].Question.ID, "now"))
	rest(t, events)
	if len(received) != 2 || !strings.Contains(received[1], "Half of it\n[Change main.go: done]") || !strings.HasSuffix(received[1], "Do it") {
		t.Fatalf("the engine was told: %q", received)
	}
	c, err := h.Open(all[0].Conversation)
	must(t, err)
	if r := c.Turns[0].Reply; len(r) != 3 || r[0].Text != "Half of it" || r[1].Activity.Output != "ok" || r[2].Question.Answer != "now" {
		t.Fatalf("saved: %+v", r)
	}
}
