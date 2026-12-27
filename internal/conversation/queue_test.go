package conversation

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// stage is an engine whose replies end when the test says so.
type stage struct {
	mu   sync.Mutex
	got  []string // what the user typed in each message, without what stands in front
	full []string
	ends chan Event // one for each reply
	Engine
}

func newStage() *stage {
	s := &stage{ends: make(chan Event)}
	s.Engine = Engine{
		OpenTelling: func(context.Context, EngineChoice, func(string)) (Session, error) { return "s", nil },
		Send: func(ctx context.Context, _ Session, m EngineMessage) <-chan Event {
			_, typed, _ := strings.Cut(m.Text, "The user's message:\n\n")
			s.mu.Lock()
			s.got, s.full = append(s.got, typed), append(s.full, m.Text)
			s.mu.Unlock()
			out := make(chan Event)
			go func() {
				defer close(out)
				select {
				case ev := <-s.ends:
					out <- ev
				case <-ctx.Done():
				}
			}()
			return out
		},
		Cancel: func(Session) error { s.ends <- Event{Kind: Failed, Text: "cancelled"}; return nil },
		Close:  func(Session) {},
	}
	return s
}

func (s *stage) received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.got)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("it did not happen: %s", what)
		}
	}
}

// free waits until no turn runs. A turn is saved a moment before that.
func free(t *testing.T, h *Head, conversation string) {
	t.Helper()
	eventually(t, "it is free", func() bool {
		ctx, leave := context.WithCancel(context.Background())
		defer leave()
		_, runs := h.Follow(ctx, conversation)
		return !runs
	})
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// texts are the waiting messages, a held one with a star.
func texts(t *testing.T, h *Head, id string) string {
	t.Helper()
	all, err := h.Waiting(id)
	must(t, err)
	var out []string
	for _, w := range all {
		if w.Held {
			w.Text += "*"
		}
		out = append(out, w.Text)
	}
	return strings.Join(out, " ")
}

func idOf(t *testing.T, h *Head, conversation, text string) string {
	t.Helper()
	all, err := h.Waiting(conversation)
	must(t, err)
	for _, w := range all {
		if w.Text == text {
			return w.ID
		}
	}
	t.Fatalf("%q does not wait", text)
	return ""
}

func TestMessagesWaitInOrderAndSurviveARestart(t *testing.T) {
	s, store := newStage(), memoryStore()
	h := connected(Needs{Engine: s.Engine, Store: store})
	events := h.Take(context.Background(), Message{Text: "one"})
	first, _ := next(t, events)
	id := first.Conversation
	queue := func(text string) {
		t.Helper()
		_, err := h.Queue(Message{Conversation: id, Text: text})
		must(t, err)
	}
	for _, text := range []string{"two", "three", "four", "five"} {
		queue(text)
	}
	must(t, h.EditWaiting(id, idOf(t, h, id, "two"), "two", "2"))
	must(t, h.MoveWaiting(id, idOf(t, h, id, "four"), idOf(t, h, id, "2")))
	must(t, h.RemoveWaiting(id, idOf(t, h, id, "three")))
	if got := texts(t, h, id); got != "four 2 five" {
		t.Fatalf("waiting: %s", got)
	}
	if err := h.SendNow(id, idOf(t, h, id, "2")); !errors.Is(err, errNotAdds) || texts(t, h, id) != "2 four five" {
		t.Fatalf("send now without Add: %v, %s", err, texts(t, h, id))
	}

	s.ends <- Event{Kind: Finished}
	rest(t, events)
	eventually(t, "the next goes out by itself", func() bool { return slices.Equal(s.received(), []string{"one", "2"}) })
	if stream, runs := h.Follow(context.Background(), id); !runs {
		t.Fatal("the reply to a message that waited cannot be followed")
	} else {
		h.StopTurn(id, last(t, h, id).ID)
		if all := rest(t, stream); !all[len(all)-1].Stopped {
			t.Fatalf("not stopped: %+v", all)
		}
	}
	if got := texts(t, h, id); got != "four* five*" {
		t.Fatalf("after Stop: %s", got)
	}
	// What is written after a stop is not held, and the held ones stay.
	queue("six")
	eventually(t, "a new message goes out", func() bool { return len(s.received()) == 3 })
	s.ends <- Event{Kind: Finished}
	eventually(t, "the turn is saved", func() bool { c, _ := h.Open(id); return c.Turns[2].State == TurnFinished })
	h.Close()

	h = connected(Needs{Engine: s.Engine, Store: store})
	list, err := h.Conversations()
	if err != nil || list[0].Waiting != 2 || texts(t, h, id) != "four* five*" {
		t.Fatalf("after a restart: %+v %v", list, err)
	}
	must(t, h.GoOn(id))
	for range 2 {
		s.ends <- Event{Kind: Finished}
	}
	eventually(t, "all are sent", func() bool { return texts(t, h, id) == "" && len(s.received()) == 5 })
	if got := strings.Join(s.received(), " "); got != "one 2 six four five" {
		t.Fatalf("sent: %s", got)
	}
	h.Close()
}

func TestAFailureHoldsWhatWaits(t *testing.T) {
	s := newStage()
	h := connected(Needs{Engine: s.Engine, Store: memoryStore()})
	events := h.Take(context.Background(), Message{Text: "one"})
	first, _ := next(t, events)
	_, err := h.Queue(Message{Conversation: first.Conversation, Text: "two"})
	must(t, err)
	s.ends <- Event{Kind: Failed, Text: "Broken."}
	rest(t, events)
	if got := texts(t, h, first.Conversation); got != "two*" || len(s.received()) != 1 {
		t.Fatalf("after a failure: %s", got)
	}
	must(t, h.Delete(first.Conversation))
	if got := texts(t, h, first.Conversation); got != "" {
		t.Fatalf("after Delete: %s", got)
	}
}

func TestSendNowAddsToTheRunningTurnAndANoCarriesWords(t *testing.T) {
	s := newStage()
	var added []string
	s.Add = func(_ context.Context, _ Session, m EngineMessage) error {
		added = append(added, m.Text)
		return nil
	}
	s.Answer = func(Session, string, string) error { return nil }
	send, asked := s.Send, true
	s.Engine.Send = func(ctx context.Context, x Session, m EngineMessage) <-chan Event {
		in, out := send(ctx, x, m), make(chan Event)
		go func() {
			defer close(out)
			if asked {
				asked = false
				out <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Delete it?", Choices: []Choice{{ID: "n", Label: "No", No: true}}}}
			}
			for ev := range in {
				out <- ev
			}
		}()
		return out
	}
	h := connected(Needs{Engine: s.Engine, Store: memoryStore()})
	events := h.Take(context.Background(), Message{Text: "one"})
	id := until(t, events, Asked)[0].Conversation
	must(t, h.AnswerWith(id, "q", "n", " It is still used. "))
	if ev := until(t, events, Answered); ev[len(ev)-1].Question.Words != "It is still used." {
		t.Fatalf("answered: %+v", ev)
	}
	if ev := until(t, events, AddedToTurn); ev[len(ev)-1].Added.Text != "It is still used." {
		t.Fatalf("added: %+v", ev)
	}
	if len(added) != 1 || !strings.Contains(added[0], `chose "No"`) || !strings.Contains(added[0], "Delete it?") {
		t.Fatalf("the engine was told: %q", added)
	}
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	c, err := h.Open(id)
	must(t, err)
	r := c.Turns[0].Reply
	if len(c.Turns) != 1 || len(r) != 2 || r[0].Question.Words != "It is still used." || r[1].Added == nil || texts(t, h, id) != "" {
		t.Fatalf("saved: %+v", c.Turns)
	}

	// Without Add the words are the next message.
	s.Engine.Add, asked = nil, true
	h = connected(Needs{Engine: s.Engine, Store: memoryStore()})
	events = h.Take(context.Background(), Message{Text: "one"})
	id = until(t, events, Asked)[0].Conversation
	must(t, h.AnswerWith(id, "q", "n", "Not now"))
	if got := texts(t, h, id); got != "Not now" {
		t.Fatalf("waiting: %s", got)
	}
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	eventually(t, "the words go out", func() bool { got := s.received(); return got[len(got)-1] == "Not now" })
	s.ends <- Event{Kind: Finished}
	h.Close()
}

// Messages written at the very moment a turn ends are neither lost nor sent twice.
func TestNoMessageIsLostAtTheEndOfATurn(t *testing.T) {
	var mu sync.Mutex
	sent := map[string]int{}
	engine := scripted(Event{Kind: Finished})
	send := engine.Send
	engine.Send = func(ctx context.Context, s Session, m EngineMessage) <-chan Event {
		_, typed, _ := strings.Cut(m.Text, "The user's message:\n\n")
		mu.Lock()
		sent[typed]++
		mu.Unlock()
		return send(ctx, s, m)
	}
	h := connected(Needs{Engine: engine, Store: memoryStore()})
	id := rest(t, h.Take(context.Background(), Message{Text: "start"}))[0].Conversation
	const many = 60
	var writing sync.WaitGroup
	for n := range many {
		writing.Go(func() {
			if _, err := h.Queue(Message{Conversation: id, Text: strings.Repeat("x", n+1)}); err != nil {
				t.Error(err)
			}
		})
	}
	writing.Wait()
	eventually(t, "all are sent", func() bool { mu.Lock(); defer mu.Unlock(); return len(sent) == many+1 })
	h.Close()
	for text, times := range sent {
		if times != 1 {
			t.Fatalf("%q was sent %d times", text, times)
		}
	}
}

// Nobody knows whether the engine has an addition that it did not confirm.
func TestUnconfirmedAdditionIsNotSentAgainByItself(t *testing.T) {
	s := newStage()
	s.Add = func(ctx context.Context, _ Session, _ EngineMessage) error { <-ctx.Done(); return ctx.Err() }
	h := New()
	h.patience = 10 * time.Millisecond
	h.Connect(Needs{ReplayFor: allowHistory, Engine: s.Engine, Store: memoryStore()})
	events := h.Take(context.Background(), Message{Text: "one"})
	first, _ := next(t, events)
	eventually(t, "the engine has it", func() bool { return len(s.received()) == 1 })
	id, err := h.Queue(Message{Conversation: first.Conversation, Text: "two"})
	must(t, err)
	if err := h.SendNow(first.Conversation, id); !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("send now: %v", err)
	}
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	h.Close()
	if got := texts(t, h, first.Conversation); got != "two*" || len(s.received()) != 1 {
		t.Fatalf("waiting %q, sent %q", got, s.received())
	}
}

// What waits when a reply fails is held. What the user writes after they were told of the
// failure is not, also when the turn goes on.
func TestWhatIsWrittenAfterAFailureGoesOut(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}})
	_, lead := d.got(t, "lead a", 1)
	_, second := d.got(t, "second b", 1)
	id := until(t, events, VoiceStarted)[0].Conversation
	_, err := h.Queue(Message{Conversation: id, Text: "before", Who: SeatLead})
	must(t, err)
	lead.says <- Event{Kind: Failed, Text: "Broken."}
	until(t, events, VoiceEnded)
	_, err = h.Queue(Message{Conversation: id, Text: "after", Who: SeatLead})
	must(t, err)
	second.reply("y")
	rest(t, events)
	text, lead := d.got(t, "lead a", 2)
	contains(t, text, "after")
	if got := texts(t, h, id); got != "before*" {
		t.Errorf("waiting: %s", got)
	}
	lead.reply("x")
}
