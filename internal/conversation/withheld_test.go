package conversation

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// marks tells for each turn of a conversation whether it is withheld from engines.
func marks(t *testing.T, h *Head, id string) []bool {
	t.Helper()
	c, err := h.Open(id)
	must(t, err)
	var all []bool
	for _, turn := range c.Turns {
		all = append(all, turn.Withheld)
	}
	return all
}

func TestForgottenPartIsMarked(t *testing.T) {
	store, allowed := memoryStore(), allowHistory
	open := func() *Head {
		return connected(Needs{
			Engine: scripted(Event{Kind: TextPiece, Text: "Noted."}, Event{Kind: Finished}), Store: store,
			ReplayFor: func(engine string) Replay { return allowed(engine) },
		})
	}
	h := open()
	first := rest(t, h.Take(t.Context(), Message{Engine: "a", Text: "The gate code is Heron", Before: []Said{
		{Turn: "imported", Oldest: time.Now().Add(-time.Hour), User: "Who keeps the gate?", Reply: "Nobody yet."},
	}}))[0]
	id := first.Conversation
	if got := marks(t, h, id); !slices.Equal(got, []bool{false}) {
		t.Fatalf("marked before anything was forgotten: %v", got)
	}

	allowed = replaySince(time.Now())
	rest(t, h.Take(t.Context(), Message{Conversation: id, Text: "What is next?"}))
	rest(t, h.Take(t.Context(), Message{Conversation: id, Text: "Say the first one again", Sources: []string{first.Turn}}))
	want := []bool{true, false, true} // the last one was made of the first
	if got := marks(t, h, id); !slices.Equal(got, want) {
		t.Errorf("after forgetting: %v", got)
	}
	copy, err := h.Copy(id, "")
	must(t, err)
	if got := marks(t, h, copy.ID); !slices.Equal(got, want) {
		t.Errorf("in a copy: %v", got)
	}
	h.Close()

	h = open()
	c, err := h.Open(id)
	must(t, err)
	if got := marks(t, h, id); !slices.Equal(got, want) {
		t.Errorf("after a restart: %v", got)
	}
	if c.Turns[0].Text != "The gate code is Heron" || spoken(c.Turns[0].Reply) != "Noted." {
		t.Errorf("the user no longer sees the turn: %+v", c.Turns[0])
	}
	if len(c.Before) != 1 || !c.Before[0].Withheld || c.Before[0].User != "Who keeps the gate?" {
		t.Errorf("what came before the conversation: %+v", c.Before)
	}
	told, err := h.ForEngine(id, "a")
	must(t, err)
	if len(told) != 1 || told[0].Turn != c.Turns[1].ID {
		t.Errorf("engines are told other turns than those without a mark: %+v", told)
	}
	h.Close()

	allowed = allowHistory
	h = open()
	defer h.Close()
	if got := marks(t, h, id); slices.Contains(got, true) {
		t.Errorf("the mark was saved: %v", got)
	}
}

// The engine is just being told a running turn, so the mark comes when its reply is over.
func TestRunningTurnIsMarkedAtItsEnd(t *testing.T) {
	s := newStage()
	allowed := allowHistory
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(), ReplayFor: func(engine string) Replay { return allowed(engine) }})
	defer h.Close()
	events := h.Take(t.Context(), Message{Engine: "a", Text: "first"})
	first, _ := next(t, events)
	eventually(t, "sent", func() bool { return len(s.received()) == 1 })
	allowed = replaySince(time.Now())
	if got := marks(t, h, first.Conversation); !slices.Equal(got, []bool{false}) {
		t.Errorf("while it runs: %v", got)
	}
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	if got := marks(t, h, first.Conversation); !slices.Equal(got, []bool{true}) {
		t.Errorf("after its end: %v", got)
	}
}

// While no engine may be told anything, every turn has the mark.
func TestAllIsMarkedWithoutPermission(t *testing.T) {
	h := New()
	h.Connect(Needs{Engine: scripted(Event{Kind: Finished}), Store: memoryStore(), ReplayFor: func(string) Replay { return Replay{} }})
	defer h.Close()
	id := rest(t, h.Take(t.Context(), Message{Engine: "a", Text: "first"}))[0].Conversation
	if got := marks(t, h, id); !slices.Equal(got, []bool{true}) {
		t.Errorf("without permission: %v", got)
	}
}

// A silent engine in one conversation holds up nothing in another one.
func TestAnotherConversationAnswersMeanwhile(t *testing.T) {
	silent := make(chan struct{})
	engine := scripted()
	engine.Send = func(ctx context.Context, _ Session, m EngineMessage) <-chan Event {
		out := make(chan Event, 1)
		go func() {
			defer close(out)
			if strings.HasSuffix(m.Text, "Plan a shop") {
				<-silent
			}
			out <- Event{Kind: Finished}
		}()
		return out
	}
	h := connected(Needs{Engine: engine, Store: memoryStore()})
	defer h.Close()
	waits := h.Take(t.Context(), Message{Engine: "a", Text: "Plan a shop"})
	first, _ := next(t, waits)
	all := rest(t, h.Take(t.Context(), Message{Engine: "a", Text: "What is Go?"}))
	if end := all[len(all)-1]; end.Kind != Finished || end.Conversation == first.Conversation {
		t.Errorf("the second conversation ended with %+v", end)
	}
	if got := last(t, h, first.Conversation); got.State != TurnRunning {
		t.Errorf("the first conversation is %s", got.State)
	}
	close(silent)
	rest(t, waits)
}
