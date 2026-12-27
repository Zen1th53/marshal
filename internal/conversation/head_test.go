package conversation

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// memoryStore is a store that is a map.
func memoryStore() Store {
	var mu sync.Mutex
	kept := map[[2]string]Record{}
	return Store{
		Save: func(r Record) error {
			mu.Lock()
			defer mu.Unlock()
			kept[[2]string{r.Kind, r.Key}] = r
			return nil
		},
		Load: func(kind, key string) (Record, bool, error) {
			mu.Lock()
			defer mu.Unlock()
			r, found := kept[[2]string{kind, key}]
			return r, found, nil
		},
		List: func(kind string) ([]Record, error) {
			mu.Lock()
			defer mu.Unlock()
			var all []Record
			for k, r := range kept {
				if k[0] == kind {
					all = append(all, r)
				}
			}
			return all, nil
		},
		Delete: func(kind, key string) error {
			mu.Lock()
			defer mu.Unlock()
			delete(kept, [2]string{kind, key})
			return nil
		},
	}
}

// next reads one event and fails the test when it does not come.
func next(t *testing.T, events <-chan Event) (Event, bool) {
	t.Helper()
	select {
	case ev, open := <-events:
		return ev, open
	case <-time.After(10 * time.Second):
		t.Fatal("no event came")
		return Event{}, false
	}
}

func TestMessageQuestionReplySavedAndFound(t *testing.T) {
	answers := make(chan string, 1)
	var received []string
	opened, closed := 0, 0
	engine := Engine{
		OpenTelling: func(context.Context, EngineChoice, func(string)) (Session, error) { opened++; return "s1", nil },
		Send: func(_ context.Context, _ Session, m EngineMessage) <-chan Event {
			received = append(received, m.Text)
			out := make(chan Event)
			go func() {
				defer close(out)
				out <- Event{Kind: Thinking, On: true, Text: "hm"}
				out <- Event{Kind: TextPiece, Text: "I will "}
				out <- Event{Kind: TextPiece, Text: "look."}
				out <- Event{Kind: ActivityStep, Activity: Activity{ID: "a", Title: "Read main.go", State: ActivityStarted}}
				out <- Event{Kind: ActivityStep, Activity: Activity{ID: "a", State: ActivityDone}}
				out <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Change it?", Choices: []Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
				out <- Event{Kind: TextPiece, Text: "You chose " + <-answers}
				out <- Event{Kind: Finished, Facts: Facts{Engine: "Fake", Model: "fake-1", TokensIn: 3, TokensOut: 7}}
			}()
			return out
		},
		Answer: func(_ Session, _, choice string) error { answers <- choice; return nil },
		Cancel: func(Session) error { return nil },
		Close:  func(Session) { closed++ },
	}
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory, Engine: engine, Store: memoryStore()})

	if _, open := next(t, h.Take(context.Background(), Message{Text: " \n"})); open {
		t.Fatal("an empty message was sent")
	}

	var kinds []string
	var id string
	events := h.Take(context.Background(), Message{Text: "Please look at the Parser", Engine: "fake"})
	for ev, open := next(t, events); open; ev, open = next(t, events) {
		kinds = append(kinds, string(ev.Kind))
		if id = ev.Conversation; id == "" {
			t.Fatal("an event without the conversation's id")
		}
		switch ev.Kind {
		case ActivityStep:
			if ev.Activity.Title != "Read main.go" {
				t.Fatalf("an activity without its title: %+v", ev.Activity)
			}
		case Asked:
			busy := h.Take(context.Background(), Message{Conversation: id, Text: "and?"})
			var last Event
			for e, open := next(t, busy); open; e, open = next(t, busy) {
				last = e
			}
			if last.Kind != Failed || last.Text != busySentence {
				t.Fatalf("a second turn ran beside the first: %+v", last)
			}
			if h.Answer(id, "q", "maybe") == nil {
				t.Fatal("an answer that is no choice was taken")
			}
			if err := h.Answer(id, "q", "n"); err != nil {
				t.Fatal(err)
			}
			if h.Answer(id, "q", "y") == nil {
				t.Fatal("a second answer was taken")
			}
			if err := h.Rename(id, "My parser"); err != nil {
				t.Fatal(err)
			}
		case Finished:
			if ev.Facts.Model != "fake-1" || ev.Facts.TokensOut != 7 || ev.Facts.Sent.IsZero() || ev.Facts.Duration == 0 {
				t.Fatalf("facts: %+v", ev.Facts)
			}
			c, err := h.Open(id) // saved before the last event
			if err != nil || len(c.Turns) != 1 || c.Turns[0].State != TurnFinished {
				t.Fatalf("not saved: %+v %v", c, err)
			}
			r := c.Turns[0].Reply
			if len(r) == 0 || r[0].Thought != "hm" {
				t.Fatalf("saved reply: %+v", r)
			}
			if r = r[1:]; len(r) != 4 || r[0].Text != "I will look." || r[1].Activity.State != ActivityDone ||
				r[1].Activity.Title != "Read main.go" || r[2].Question.Answer != "n" || r[3].Text != "You chose n" {
				t.Fatalf("saved reply: %+v", r)
			}
		}
	}
	// progress: the message is sent, the engine started, its first word waited for; thinking:
	// when the engine does, with its text, and off when the reply begins
	want := "progress progress progress thinking thinking text text activity activity question answered text finished"
	if got := strings.Join(kinds, " "); got != want {
		t.Fatalf("stream:\n%s\nwant:\n%s", got, want)
	}

	// The second message goes to the same session, without the introduction.
	answers <- "y"
	events = h.Take(context.Background(), Message{Conversation: id, Text: "Again", Engine: "fake"})
	for _, open := next(t, events); open; _, open = next(t, events) {
	}
	if opened != 1 || !strings.HasPrefix(received[0], "You are the Marshal") || !strings.HasSuffix(received[1], "\n\nThe user's message:\n\nAgain") || strings.Contains(received[1], "You are the Marshal") {
		t.Fatalf("opened %d sessions, the engine received %q", opened, received)
	}

	list, err := h.Conversations()
	if err != nil || len(list) != 1 || list[0].Title != "My parser" {
		t.Fatalf("list: %+v %v", list, err)
	}
	found, err := h.Find(context.Background(), "the parser")
	if err != nil || len(found) != 1 || found[0].Conversation != id || found[0].Turn == "" || !found[0].Last.Equal(list[0].Last) {
		t.Fatalf("found: %+v %v", found, err)
	}
	if err := h.Delete(id); err != nil {
		t.Fatal(err)
	}
	if list, _ := h.Conversations(); len(list) != 0 || closed != 1 {
		t.Fatalf("after delete: %+v, %d sessions closed", list, closed)
	}
}

func TestStopKeepsWhatArrived(t *testing.T) {
	cancelled := make(chan struct{})
	engine := Engine{
		OpenTelling: func(context.Context, EngineChoice, func(string)) (Session, error) { return "s1", nil },
		Send: func(context.Context, Session, EngineMessage) <-chan Event {
			out := make(chan Event)
			go func() {
				defer close(out)
				out <- Event{Kind: TextPiece, Text: "Half an ans"}
				out <- Event{Kind: ActivityStep, Activity: Activity{ID: "a", Title: "Run", State: ActivityStarted}}
				<-cancelled
				out <- Event{Kind: Failed, Text: "cancelled", Facts: Facts{Engine: "Fake", Model: "Fake One"}}
			}()
			return out
		},
		Cancel: func(Session) error { close(cancelled); return nil },
		Close:  func(Session) {},
	}
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory, Engine: engine, Store: memoryStore()})

	var id string
	var last Event
	events := h.Take(context.Background(), Message{Text: "Go", Engine: "fake", Model: "fake-1"})
	for ev, open := next(t, events); open; ev, open = next(t, events) {
		id, last = ev.Conversation, ev
		if ev.Kind == ActivityStep && ev.Activity.State == ActivityStarted {
			if c, err := h.Open(id); err != nil || c.Turns[0].State != TurnRunning {
				t.Fatalf("while it runs: %+v %v", c, err)
			}
			h.StopTurn(id, ev.Turn)
			time.Sleep(1200 * time.Millisecond) // a slow reader still gets the last event
		}
	}
	if last.Kind != Finished || !last.Stopped {
		t.Fatalf("last event: %+v", last)
	}
	c, err := h.Open(id)
	if err != nil || len(c.Turns) != 1 {
		t.Fatalf("%+v %v", c, err)
	}
	turn := c.Turns[0]
	if turn.State != TurnStopped || turn.Facts.Engine != "Fake" || turn.Facts.Model != "Fake One" || len(turn.Reply) != 2 || turn.Reply[0].Text != "Half an ans" ||
		turn.Reply[1].Activity.State != ActivityFailed {
		t.Fatalf("saved turn: %+v", turn)
	}
	h.Close()
}

func TestFindStopsReadingTurnsWhenCancelled(t *testing.T) {
	store := memoryStore()
	h := connected(Needs{Engine: scripted(Event{Kind: Finished}), Store: store})
	id := rest(t, h.Take(context.Background(), Message{Text: "one"}))[0].Conversation
	rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "two"}))
	h.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	load, reads := store.Load, 0
	store.Load = func(kind, key string) (Record, bool, error) {
		if kind == "turn" {
			reads++
			cancel()
		}
		return load(kind, key)
	}
	h = connected(Needs{Store: store})
	defer h.Close()
	if found, err := h.Find(ctx, "one"); err != context.Canceled || reads != 1 || len(found) != 0 {
		t.Fatalf("read %d turns, got %+v, %v", reads, found, err)
	}
}
