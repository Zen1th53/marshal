package conversation

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"
)

// slowEnd is a store that is slow to say that the end of a turn is written: whoever reads
// it finds the end already, while the turn still waits for the disk.
func slowEnd(store Store, by time.Duration) Store {
	save := store.Save
	store.Save = func(r Record) error {
		err := save(r)
		var t Turn
		if r.Kind == "turn" && json.Unmarshal(r.Data, &t) == nil && !t.CutOff && (t.SecondReply == nil || !t.SecondReply.CutOff) {
			time.Sleep(by)
		}
		return err
	}
	return store
}

// A window that finds a turn ended sends the next message at once, and it is taken.
func TestATurnShownAsEndedTakesTheNextMessage(t *testing.T) {
	second := &Voice{Engine: "b"}
	said := []Event{{Kind: TextPiece, Text: "Yes."}, {Kind: Finished}}
	for name, c := range map[string]struct {
		m    Message
		says []Event
		ends TurnState
	}{
		"only the lead of two":  {Message{Engine: "a", Second: second, Who: SeatLead}, said, TurnFinished},
		"both":                  {Message{Engine: "a", Second: second}, said, TurnFinished},
		"only the second":       {Message{Engine: "a", Second: second, Who: SeatSecond}, said, TurnFinished},
		"one model":             {Message{Engine: "a"}, said, TurnFinished},
		"one model that failed": {Message{Engine: "a"}, []Event{{Kind: Failed, Text: "No."}}, TurnFailed},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDuo()
			d.Engine.Send = scripted(c.says...).Send
			d.Store = slowEnd(d.Store, 400*time.Millisecond)
			h := connected(d.Needs)
			defer h.Close()
			c.m.Text = "one"
			events := h.Take(context.Background(), c.m)
			first, _ := next(t, events)
			go func() {
				for range events {
				}
			}()
			var shown Turn
			eventually(t, "the turn is shown as ended", func() bool {
				open, err := h.Open(first.Conversation)
				if err != nil || len(open.Turns) == 0 { // not saved yet
					return false
				}
				shown = open.Turns[0]
				if shown.State == TurnRunning && (shown.Reply != nil || shown.Failure != "" || shown.Facts.Duration != 0) {
					t.Fatalf("it runs, and its end is shown: %+v", shown)
				}
				return shown.State != TurnRunning
			})
			all := rest(t, h.Take(context.Background(), Message{Conversation: first.Conversation, Text: "two"}))
			if end := all[len(all)-1]; end.Text == busySentence {
				t.Fatalf("shown as %s, and the next message is refused: %s", shown.State, end.Text)
			}
			if shown.State != c.ends {
				t.Fatalf("it ended as %s", shown.State)
			}
		})
	}
}

// A turn that ends while a window reads the conversation is not shown as running: nobody
// would tell that window of the end any more.
func TestATurnThatEndsWhileItIsReadIsShownAsEnded(t *testing.T) {
	says, store := make(chan Event), memoryStore()
	engine := scripted()
	engine.Send = func(context.Context, Session, EngineMessage) <-chan Event { return says }
	var h *Head
	var conversation string
	var reading atomic.Bool
	slow := store
	slow.Load = func(kind, key string) (Record, bool, error) {
		if kind == "turn" && reading.CompareAndSwap(true, false) {
			says <- Event{Kind: Finished}
			free(t, h, conversation)
		}
		return store.Load(kind, key)
	}
	h = connected(Needs{Engine: engine, Store: slow})
	defer h.Close()
	events := h.Take(context.Background(), Message{Text: "one"})
	says <- Event{Kind: TextPiece, Text: "Yes."}
	conversation = until(t, events, TextPiece)[0].Conversation
	go func() {
		for range events {
		}
	}()
	reading.Store(true)
	if turn := last(t, h, conversation); turn.State != TurnFinished || len(turn.Reply) != 1 {
		t.Fatalf("it is over, and shown as %+v", turn)
	}
}
