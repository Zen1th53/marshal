package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// quick saves a reply so often that a test need not wait.
func quick(n Needs) *Head {
	h := New()
	h.every, h.look, h.spare = time.Millisecond, 5*time.Millisecond, time.Millisecond
	if n.ReplayFor == nil {
		n.ReplayFor = allowHistory
	}
	h.Connect(n)
	return h
}

// saved is a turn as another Marshal finds it.
func saved(t *testing.T, store Store, id string) Turn {
	t.Helper()
	c, err := connected(Needs{Engine: scripted(), Store: store}).Open(id)
	must(t, err)
	return c.Turns[len(c.Turns)-1]
}

func TestWhatCameOfAReplyIsThereAfterACrash(t *testing.T) {
	store, says := memoryStore(), make(chan Event)
	engine := scripted()
	engine.Send = func(context.Context, Session, EngineMessage) <-chan Event { return says }
	h := quick(Needs{Engine: engine, Store: store})
	events := h.Take(context.Background(), Message{Text: "one"})
	first, _ := next(t, events)
	id := first.Conversation
	go func() {
		for range events {
		}
	}()
	says <- Event{Kind: Thinking, On: true, Text: "Hm."}
	says <- Event{Kind: TextPiece, Text: "Half of it."}
	says <- Event{Kind: StepsTold, Steps: []Step{{Text: "Look", State: ActivityStarted}}}
	says <- Event{Kind: ActivityStep, Activity: Activity{ID: "a", Title: "Change main.go", State: ActivityStarted}}
	eventually(t, "it is saved", func() bool { return len(saved(t, store, id).Reply) == 3 })

	last := saved(t, store, id)
	if !last.CutOff || !last.EndedByMarshal || last.State != TurnStopped || last.Facts.Duration != 0 || len(last.Steps) != 1 ||
		last.Reply[0].Thought != "Hm." || last.Reply[1].Text != "Half of it." || last.Reply[2].Activity.State != ActivityFailed {
		t.Fatalf("after the crash: %+v", last)
	}
	// While it runs, Follow tells all of it, so nothing stands twice.
	if c, err := h.Open(id); err != nil || c.Turns[0].State != TurnRunning || c.Turns[0].Reply != nil || c.Turns[0].Steps != nil {
		t.Fatalf("while it runs: %+v %v", c.Turns, err)
	}

	// It can still be sent again, and the engine is told what had come.
	s := newStage()
	after := connected(Needs{Engine: s.Engine, Store: store})
	must(t, after.SendAgain(id, first.Turn))
	eventually(t, "it is sent again", func() bool { return len(s.received()) == 1 })
	if !strings.Contains(s.full[0], "Half of it.") || !strings.Contains(s.full[0], "ended before the reply was complete") {
		t.Fatalf("the engine was told %q", s.full[0])
	}
	s.ends <- Event{Kind: Finished}
	after.Close()
	says <- Event{Kind: Finished}
	h.Close()
}

// The disk is slow: the end of the reply is not replaced by what had come before.
func TestTheEndIsSavedLast(t *testing.T) {
	store, says := memoryStore(), make(chan Event)
	slow := store
	var turns atomic.Int32
	slow.Save = func(r Record) error {
		if r.Kind == "turn" && turns.Add(1) == 2 {
			time.Sleep(50 * time.Millisecond)
		}
		return store.Save(r)
	}
	engine := scripted()
	engine.Send = func(context.Context, Session, EngineMessage) <-chan Event { return says }
	h := quick(Needs{Engine: engine, Store: slow})
	events := h.Take(context.Background(), Message{Text: "one"})
	says <- Event{Kind: TextPiece, Text: "Half"}
	eventually(t, "a slow save runs", func() bool { return turns.Load() == 2 })
	says <- Event{Kind: TextPiece, Text: " and half."}
	says <- Event{Kind: Finished}
	id := rest(t, events)[0].Conversation
	h.Close()
	if last := saved(t, store, id); last.State != TurnFinished || last.CutOff || last.Reply[0].Text != "Half and half." {
		t.Fatalf("saved: %+v", last)
	}
}

func TestWhatBothModelsSaidIsThereAfterACrash(t *testing.T) {
	d := newDuo()
	h := quick(d.Needs)
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a", Second: &Voice{Engine: "b"}})
	first, _ := next(t, events)
	_, second := d.got(t, "second b", 1)
	second.says <- Event{Kind: TextPiece, Text: "I would wait"}
	eventually(t, "the first words are saved", func() bool {
		last := saved(t, d.Store, first.Conversation)
		return len(last.SecondReply.Reply) == 2 && last.CutOff
	})
	second.reply(".")
	_, lead := d.got(t, "lead a", 1)
	lead.says <- Event{Kind: TextPiece, Text: "I do it"}
	eventually(t, "both are saved", func() bool {
		last := saved(t, d.Store, first.Conversation)
		return last.CutOff && len(last.Reply) == 2 && last.Reply[1].Text == "I do it" && len(last.SecondReply.Reply) == 2 && last.SecondReply.Reply[1].Text == "I would wait."
	})
	lead.reply(".")
	rest(t, events)
	h.Close()
	if last := saved(t, d.Store, first.Conversation); last.CutOff || last.Reply[1].Text != "I do it." || last.SecondReply.Reply[1].Text != "I would wait." {
		t.Fatalf("at the end: %+v", last)
	}
}

// An earlier Marshal saved a turn as stopped before its reply came, and said no more when it
// was killed. Only a reply that came to an end has a duration.
func TestOldRecordsTellWhoEndedAReply(t *testing.T) {
	store := memoryStore()
	h := connected(Needs{Engine: scripted(Event{Kind: Finished}), Store: store})
	id := rest(t, h.Take(context.Background(), Message{Text: "one"}))[0].Conversation
	for _, took := range []time.Duration{0, time.Second} {
		must(t, h.changeLast(id, func(turn *Turn) error {
			turn.State, turn.Facts.Duration = TurnStopped, took
			return nil
		}))
		last := saved(t, store, id)
		if last.EndedByMarshal != (took == 0) || last.CutOff {
			t.Fatalf("after %v: %+v", took, last)
		}
	}
}

// What a window hears when the user decides in another one.
func TestEveryWindowHearsThatACutOffMessageIsSettled(t *testing.T) {
	store := memoryStore()
	id := rest(t, connected(Needs{Engine: scripted(Event{Kind: Finished}), Store: store}).Take(context.Background(), Message{Text: "one"}))[0].Conversation
	records, err := store.List("turn")
	must(t, err)
	var turn Turn
	must(t, json.Unmarshal(records[0].Data, &turn))
	turn.State, turn.CutOff = TurnStopped, true
	records[0].Data, err = json.Marshal(turn)
	must(t, err)
	must(t, store.Save(records[0]))

	h := connected(Needs{Engine: scripted(), Store: store})
	news := h.Watch(context.Background())
	must(t, h.Leave(id, turn.ID))
	select {
	case n := <-news:
		if n.Kind != NewsSettled || n.Conversation != id || n.Turn != turn.ID {
			t.Fatalf("news: %+v", n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no news")
	}
	h.Close()
}
