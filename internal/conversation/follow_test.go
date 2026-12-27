package conversation

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// rest reads a stream to its end.
func rest(t *testing.T, events <-chan Event) []Event {
	t.Helper()
	var all []Event
	for ev, open := next(t, events); open; ev, open = next(t, events) {
		all = append(all, ev)
	}
	return all
}

// until reads a stream up to the first event of a kind.
func until(t *testing.T, events <-chan Event, kind EventKind) []Event {
	t.Helper()
	var all []Event
	for {
		ev, open := next(t, events)
		if !open {
			t.Fatalf("no %s in %+v", kind, all)
		}
		if all = append(all, ev); ev.Kind == kind {
			return all
		}
	}
}

func TestOtherWindowsFollowARunningTurn(t *testing.T) {
	answers := make(chan string, 1)
	engine := Engine{
		OpenTelling: func(context.Context, EngineChoice, func(string)) (Session, error) { return "s", nil },
		Send: func(context.Context, Session, EngineMessage) <-chan Event {
			out := make(chan Event)
			go func() {
				defer close(out)
				out <- Event{Kind: TextPiece, Text: "One. "}
				out <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Go on?", Choices: []Choice{{ID: "y", Label: "Yes"}}}}
				<-answers
				for range 100 {
					out <- Event{Kind: TextPiece, Text: "Two. "}
				}
				out <- Event{Kind: Finished}
			}()
			return out
		},
		Answer: func(_ Session, _, choice string) error { answers <- choice; return nil },
		Cancel: func(Session) error { return nil },
		Close:  func(Session) {},
	}
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory, Engine: engine, Store: memoryStore()})

	first := h.Take(context.Background(), Message{Text: "Go"})
	seen := until(t, first, Asked) // from here on nobody reads the first window
	id := seen[0].Conversation
	follow := func(ctx context.Context) <-chan Event {
		t.Helper()
		events, running := h.Follow(ctx, id)
		if !running {
			t.Fatal("the turn is not followed")
		}
		return events
	}
	second, slow := follow(context.Background()), follow(context.Background())
	ctx, leave := context.WithCancel(context.Background())
	third := follow(ctx)
	if got := until(t, second, Asked); !reflect.DeepEqual(got, seen) {
		t.Fatalf("what had arrived:\n%+v\nwant:\n%+v", got, seen)
	}
	until(t, third, Asked)
	leave()
	if got := rest(t, third); len(got) != 0 {
		t.Fatalf("after leaving: %+v", got)
	}

	if err := h.Answer(id, "q", "y"); err != nil {
		t.Fatal(err)
	}
	// One that comes now sees that the question has its answer.
	if late, running := h.Follow(context.Background(), id); running {
		all := until(t, late, Asked)
		if got := all[len(all)-1].Question.Answer; got != "y" {
			t.Fatalf("the answered question comes with the answer %q", got)
		}
		rest(t, late)
	}
	got := rest(t, second) // to the end, though the first and the slow one do not read
	if len(got) != 102 || got[0].Kind != Answered || got[0].Question.Answer != "y" || got[101].Kind != Finished {
		t.Fatalf("the rest: %d events, %+v", len(got), got[len(got)-1])
	}
	if _, running := h.Follow(context.Background(), id); running {
		t.Fatal("a turn that is over is followed")
	}
	if left := rest(t, first); !reflect.DeepEqual(left, got) {
		t.Fatalf("the first window got %d events", len(left))
	}
	if all := rest(t, slow); len(all) != len(seen)+len(got) {
		t.Fatalf("the slow window got %d events", len(all))
	}
}

func TestDeadSessionIsReplacedAtOnce(t *testing.T) {
	var opened, closed []int
	alive, received := true, ""
	engine := Engine{
		OpenTelling: func(context.Context, EngineChoice, func(string)) (Session, error) {
			opened, alive = append(opened, len(opened)+1), true
			return len(opened), nil
		},
		Alive: func(Session) bool { return alive },
		Send: func(_ context.Context, _ Session, m EngineMessage) <-chan Event {
			received = m.Text
			out := make(chan Event, 1)
			out <- Event{Kind: Finished}
			close(out)
			return out
		},
		Close: func(s Session) { closed = append(closed, s.(int)) },
	}
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory, Engine: engine, Store: memoryStore()})
	id := ""
	say := func(text string) {
		t.Helper()
		all := rest(t, h.Take(context.Background(), Message{Conversation: id, Text: text}))
		if last := all[len(all)-1]; last.Kind != Finished {
			t.Fatalf("%q was not answered: %+v", text, last)
		}
		id = all[0].Conversation
	}
	say("First")
	say("Second")
	if len(opened) != 1 {
		t.Fatalf("a living session was replaced: %v", opened)
	}
	alive = false
	say("Third")
	if len(opened) != 2 || !reflect.DeepEqual(closed, []int{1}) {
		t.Fatalf("opened %v, closed %v", opened, closed)
	}
	if !strings.Contains(received, "First") || !strings.HasSuffix(received, "Third") {
		t.Fatalf("the new session received:\n%s", received)
	}
}

func TestProgressAndButtonReachTheWindow(t *testing.T) {
	page := &Button{Title: "Get Node.js", Address: "https://nodejs.org/"}
	missing := true
	engine := Engine{
		OpenTelling: func(_ context.Context, _ EngineChoice, say func(string)) (Session, error) {
			say("Installing")
			if missing {
				return nil, &Failure{Text: "Node.js is missing.", Button: page}
			}
			return "s", nil
		},
		Send: func(context.Context, Session, EngineMessage) <-chan Event {
			out := make(chan Event, 3)
			out <- Event{Kind: Progress, Text: "Starting"}
			out <- Event{Kind: TextPiece, Text: "Hello"}
			out <- Event{Kind: Failed, Text: "Not signed in.", Button: page}
			close(out)
			return out
		},
		Close: func(Session) {},
	}
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory, Engine: engine, Store: memoryStore()})

	// say sends a message and returns what this test looks at in its events.
	id := ""
	say := func(text string) []Event {
		t.Helper()
		var all []Event
		for _, ev := range rest(t, h.Take(context.Background(), Message{Conversation: id, Text: text})) {
			id = ev.Conversation
			all = append(all, Event{Kind: ev.Kind, Text: ev.Text, On: ev.On, Button: ev.Button})
		}
		return all
	}
	all := say("Go")
	want := []Event{
		{Kind: Progress, Text: sendingLine},
		{Kind: Progress, Text: "Starting the engine…"},
		{Kind: Progress, Text: "Installing"},
		{Kind: Failed, Text: "Node.js is missing.", Button: page},
	}
	if !reflect.DeepEqual(all, want) {
		t.Fatalf("a failed opening:\n%+v", all)
	}

	missing = false
	all = say("Again")
	want = []Event{
		{Kind: Progress, Text: sendingLine},
		{Kind: Progress, Text: "Starting the engine…"},
		{Kind: Progress, Text: "Installing"},
		{Kind: Progress, Text: waitingLine},
		{Kind: Progress, Text: "Starting"},
		{Kind: TextPiece, Text: "Hello"},
		{Kind: Failed, Text: "Not signed in.", Button: page},
	}
	if !reflect.DeepEqual(all, want) {
		t.Fatalf("a failed reply:\n%+v", all)
	}
	c, err := h.Open(id)
	if err != nil || len(c.Turns) != 2 || len(c.Turns[1].Reply) != 1 || c.Turns[1].Reply[0].Text != "Hello" {
		t.Fatalf("saved: %+v %v", c, err)
	}
}
