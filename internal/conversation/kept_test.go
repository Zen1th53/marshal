package conversation

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// scripted is an engine that says the same events for every message.
func scripted(events ...Event) Engine {
	return Engine{
		OpenTelling: func(context.Context, EngineChoice, func(string)) (Session, error) { return "s", nil },
		Send: func(context.Context, Session, EngineMessage) <-chan Event {
			out := make(chan Event, len(events))
			for _, ev := range events {
				out <- ev
			}
			close(out)
			return out
		},
		Cancel: func(Session) error { return nil },
		Close:  func(Session) {},
	}
}

func allowHistory(string) Replay {
	return Replay{Revision: "unchanged", Allow: func([]string, time.Time, ...string) bool { return true }}
}

func connected(n Needs) *Head {
	if n.ReplayFor == nil {
		n.ReplayFor = allowHistory
	}
	h := New()
	h.Connect(n)
	return h
}

// The user's No is an answer: the turn goes on and is finished, and after a
// restart everything is there in the order it came.
func TestNoIsAnAnswerAndTheTurnIsKeptInOrder(t *testing.T) {
	passed := make(chan string, 1)
	engine := scripted()
	engine.Send = func(context.Context, Session, EngineMessage) <-chan Event {
		out := make(chan Event)
		go func() {
			defer close(out)
			out <- Event{Kind: TextPiece, Text: "I need to change two.txt."}
			out <- Event{Kind: ActivityStep, Activity: Activity{ID: "a", Title: "Change two.txt", State: ActivityStarted}}
			out <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Change it?", Choices: []Choice{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No", No: true}}}}
			<-passed
			out <- Event{Kind: ActivityStep, Activity: Activity{ID: "a", State: ActivityFailed}}
			out <- Event{Kind: TextPiece, Text: "Then I leave it."}
			out <- Event{Kind: Finished}
		}()
		return out
	}
	reached := false
	engine.Answer = func(_ Session, question, choice string) error {
		if !reached {
			reached = true
			return errors.New("not now")
		}
		passed <- question + " " + choice
		return nil
	}
	store := memoryStore()
	h := connected(Needs{Engine: engine, Store: store})
	events := h.Take(context.Background(), Message{Text: "Create two.txt", Engine: "fake"})
	seen := until(t, events, Asked)
	id := seen[0].Conversation
	if h.Answer(id, "q", "no") == nil {
		t.Fatal("an answer that did not arrive was taken")
	}
	if err := h.Answer(id, "q", "no"); err != nil {
		t.Fatal(err)
	}
	all := rest(t, events)
	var told []string
	for _, ev := range all {
		if ev.Kind == Answered {
			told = append(told, ev.Question.ID+"="+ev.Question.Answer)
		}
	}
	if !reflect.DeepEqual(told, []string{"q=no", "q=", "q=no"}) {
		t.Fatalf("the windows were told %q", told)
	}
	if last := all[len(all)-1]; last.Kind != Finished || last.Stopped {
		t.Fatalf("after a No: %+v", last)
	}

	h.Close()
	h = connected(Needs{Engine: engine, Store: store}) // Marshal is started again
	c, err := h.Open(id)
	if err != nil || len(c.Turns) != 1 || c.Turns[0].State != TurnFinished || c.Turns[0].Failure != "" {
		t.Fatalf("opened again: %+v %v", c, err)
	}
	want := []Part{
		{Text: "I need to change two.txt."},
		{Activity: &Activity{ID: "a", Title: "Change two.txt", State: ActivityFailed}},
		{Question: &Question{ID: "q", Text: "Change it?", Choices: []Choice{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No", No: true}}, Answer: "no"}},
		{Text: "Then I leave it."},
	}
	if got := c.Turns[0].Reply; !reflect.DeepEqual(got, want) {
		t.Fatalf("the reply opened again: %+v", got)
	}
}

// The time under a reply is what the user waited, an installation included.
func TestDurationCountsFromTheSend(t *testing.T) {
	engine := scripted(Event{Kind: Finished, Facts: Facts{Duration: time.Millisecond}})
	engine.OpenTelling = func(context.Context, EngineChoice, func(string)) (Session, error) {
		time.Sleep(100 * time.Millisecond)
		return "s", nil
	}
	h := connected(Needs{Engine: engine, Store: memoryStore()})
	all := rest(t, h.Take(context.Background(), Message{Text: "Go"}))
	last := all[len(all)-1]
	if last.Facts.Duration < 100*time.Millisecond {
		t.Fatalf("facts: %+v", last.Facts)
	}
	c, err := h.Open(last.Conversation)
	if err != nil || c.Turns[0].Facts.Duration != last.Facts.Duration {
		t.Fatalf("saved: %+v %v", c, err)
	}
}

func TestContextNotesAndButtonStayWithTheTurn(t *testing.T) {
	page := &Button{Title: "How to sign in", Address: "https://example.org/"}
	engine := scripted(
		Event{Kind: Thinking, On: true, Text: "hm"},
		Event{Kind: ContextFilled, Context: Context{Used: 10, Size: 200}},
		Event{Kind: ContextFilled},
		Event{Kind: ContextFilled, Context: Context{Used: 30, Size: 200}},
		Event{Kind: Note, Text: "The list of files is old."},
		Event{Kind: Failed, Text: "Not signed in.", Button: page},
	)
	engine.Notes = func(Session) []string { return []string{"The tools of X are not available."} }
	h := connected(Needs{Engine: engine, Store: memoryStore()})

	id := ""
	say := func(want string) {
		t.Helper()
		got := ""
		for _, ev := range rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "Go"})) {
			got, id = got+string(ev.Kind)+" ", ev.Conversation
		}
		if got != want {
			t.Fatalf("stream:\n%s\nwant:\n%s", got, want)
		}
	}
	say("progress progress note progress thinking context context note thinking failed ")
	say("progress progress thinking context context note thinking failed ") // the session is the same one
	c, err := h.Open(id)
	if err != nil || len(c.Turns) != 2 {
		t.Fatalf("%+v %v", c, err)
	}
	first := c.Turns[0]
	if first.Facts.ContextUsed != 30 || first.Facts.ContextSize != 200 || !reflect.DeepEqual(first.Button, page) ||
		!reflect.DeepEqual(first.Notes, []string{"The tools of X are not available.", "The list of files is old."}) ||
		len(first.Reply) != 1 || first.Reply[0].Thought != "hm" || len(c.Turns[1].Notes) != 1 {
		t.Fatalf("saved: %+v", c.Turns)
	}
}

// What the engine thought stands in the saved reply where it came, and nobody is told it
// again.
func TestThoughtsStayWithTheReply(t *testing.T) {
	long := strings.Repeat("so on and so on\n", 2000) + "the end"
	h := connected(Needs{Store: memoryStore(), Engine: scripted(
		Event{Kind: Thinking, On: true, Text: "First I "},
		Event{Kind: Thinking, On: true, Text: "count.\n"},
		Event{Kind: ActivityStep, Activity: Activity{ID: "a", Title: "Count", State: ActivityDone}},
		Event{Kind: Thinking, On: true, Text: " \n"},
		Event{Kind: TextPiece, Text: "Three."},
		Event{Kind: Thinking, On: true, Text: long},
		Event{Kind: Thinking},
		Event{Kind: Thinking, On: true, Text: "Another."},
		Event{Kind: Finished},
	)})
	id := rest(t, h.Take(context.Background(), Message{Text: "Go"}))[0].Conversation
	r := last(t, h, id).Reply
	if len(r) != 5 || r[0].Thought != "First I count." || r[1].Activity == nil || r[2].Text != "Three." || r[4].Thought != "Another." {
		t.Fatalf("saved: %+v", r)
	}
	if got := r[3].Thought; len(got) > 16_100 || !strings.HasPrefix(got, "…\nso on") || !strings.HasSuffix(got, "the end") {
		t.Fatalf("a long thought: %d characters, %.40q", len(got), got)
	}
	if found, err := h.Find(context.Background(), "count."); err != nil || len(found) != 0 {
		t.Fatalf("found: %+v %v", found, err)
	}
}
