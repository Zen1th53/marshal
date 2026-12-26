package conversation

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A window that shows a conversation learns that the other window started a turn
// there, that a question waits, and that both are over.
func TestWatchTellsWhatTheOtherWindowStarted(t *testing.T) {
	answers, tries := make(chan string), 0
	engine := scripted()
	asked := Question{ID: "q", Text: "Go on?", Choices: []Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}
	engine.Send = func(context.Context, Session, EngineMessage) <-chan Event {
		out := make(chan Event)
		go func() {
			defer close(out)
			out <- Event{Kind: Asked, Question: asked}
			<-answers
			out <- Event{Kind: Finished}
		}()
		return out
	}
	engine.Answer = func(_ Session, question, choice string) error {
		if question != asked.ID {
			t.Errorf("wrong engine request: %q", question)
		}
		if tries++; tries == 1 {
			return errors.New("not now")
		}
		answers <- choice
		return nil
	}
	h := connected(Needs{Engine: engine, Store: memoryStore()})
	news := func(from <-chan News) News {
		t.Helper()
		select {
		case n, open := <-from:
			if !open {
				t.Fatal("the news ended")
			}
			return n
		case <-time.After(10 * time.Second):
			t.Fatal("no news came")
			return News{}
		}
	}
	window := h.Watch(context.Background())
	h.Watch(context.Background()) // nobody reads this one, and it holds up nothing
	ctx, leave := context.WithCancel(context.Background())
	gone := h.Watch(ctx)
	leave()
	if _, open := <-gone; open {
		t.Fatal("news after leaving")
	}

	id := ""
	for round := range 2 {
		tries = 0
		events := h.Take(context.Background(), Message{Conversation: id, Text: "Go"})
		started := news(window)
		id = started.Conversation
		c, err := h.Open(id) // the user's message is there as soon as the window hears of it
		if err != nil || len(c.Turns) != round+1 || c.Turns[round].State != TurnRunning || c.Turns[round].Text != "Go" {
			t.Fatalf("at the start: %+v %v", c, err)
		}
		turn := c.Turns[round].ID
		if want := (News{Kind: NewsStarted, Conversation: id, Turn: turn}); !reflect.DeepEqual(started, want) {
			t.Fatalf("started: %+v", started)
		}
		if _, running := h.Follow(ctx, id); !running {
			t.Fatal("the started turn cannot be followed")
		}
		waits := News{Kind: NewsAsked, Conversation: id, Turn: turn, Question: asked}
		if round > 0 {
			waits.Question.ID = turn + ".1"
			if h.Answer(id, asked.ID, "y") == nil {
				t.Fatal("old click was accepted")
			}
		}
		n := news(window)
		waits.Question.At = n.Question.At // the same from now on
		if n.Question.At.IsZero() || !reflect.DeepEqual(n, waits) {
			t.Fatalf("asked: %+v", n)
		}
		// A refused message is no news, and a window opened now learns what waits.
		rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "And?"}))
		ctx, leave := context.WithCancel(context.Background())
		late := h.Watch(ctx)
		if first, second := news(late), news(late); !reflect.DeepEqual(first, started) || !reflect.DeepEqual(second, waits) {
			t.Fatalf("a late window: %+v %+v", first, second)
		}
		leave()

		answered := waits
		answered.Kind, answered.Question.Answer = NewsAnswered, asked.Choices[round].ID
		if h.Answer(id, waits.Question.ID, answered.Question.Answer) == nil {
			t.Fatal("an answer that did not arrive was taken")
		}
		if err := h.Answer(id, waits.Question.ID, answered.Question.Answer); err != nil {
			t.Fatal(err)
		}
		for _, want := range []News{answered, waits, answered, {Kind: NewsEnded, Conversation: id, Turn: turn}} {
			if n := news(window); !reflect.DeepEqual(n, want) {
				t.Fatalf("got %+v, want %+v", n, want)
			}
		}
		if c, err := h.Open(id); err != nil || c.Turns[round].State != TurnFinished {
			t.Fatalf("at the end: %+v %v", c, err)
		}
		for _, ev := range rest(t, events) {
			if ev.Turn != turn {
				t.Fatalf("an event without its turn: %+v", ev)
			}
		}
	}

	h.Close()
	select {
	case n, open := <-window:
		if open {
			t.Fatalf("news after the end: %+v", n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the news did not end with Marshal")
	}
}

// What was said elsewhere is told to every session that does not know it, and
// stays with the conversation's first turn.
func TestNewConversationGoesOnFromEarlierTurns(t *testing.T) {
	received := ""
	engine := scripted()
	engine.Send = func(_ context.Context, _ Session, m EngineMessage) <-chan Event {
		received = m.Text
		out := make(chan Event, 1)
		out <- Event{Kind: Finished}
		close(out)
		return out
	}
	needs := Needs{Engine: engine, Store: memoryStore()}
	h := connected(needs)
	before := []Said{{User: "Old question", Reply: "Old answer"}, {User: "Older words"}}
	id := rest(t, h.Take(context.Background(), Message{Text: "First", Before: before}))[0].Conversation
	const told = "The user said:\nOld question\n\nThe Marshal replied:\nOld answer\n\nThe user said:\nOlder words"
	if strings.Count(received, told) != 1 || !strings.HasSuffix(received, "\n\nFirst") {
		t.Fatalf("the first message:\n%s", received)
	}
	h.Close()
	h = connected(needs) // Marshal is started again
	rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "Second", Before: []Said{{User: "Not here"}}}))
	if strings.Count(received, told+"\n\nThe user said:\nFirst") != 1 || strings.Contains(received, "Not here") {
		t.Fatalf("after a restart:\n%s", received)
	}
	c, err := h.Open(id)
	if err != nil || c.Title != "First" || !reflect.DeepEqual(c.Turns[0].Before, before) || c.Turns[1].Before != nil {
		t.Fatalf("saved: %+v %v", c, err)
	}
}
