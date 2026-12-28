package conversation

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// played is an engine of which each session has its own model. It needs a while to open and
// a while for its first word, which names the session.
type played struct {
	mu                 sync.Mutex
	opened             []*playedSession
	set                []string      // the models that open sessions were set to
	opening, word      time.Duration // how long it takes
	setting            time.Duration
	settable, stubborn bool // it takes another model in an open session; it says so and does not
	store              Store
}

type playedSession struct {
	EngineChoice
	model  string // what it runs
	mode   string
	key    string
	closed bool
}

const allowed = 250 * time.Millisecond // what Marshal may add to the engine's own delay

func newPlayed(settable bool) *played {
	return &played{opening: 600 * time.Millisecond, word: 100 * time.Millisecond, settable: settable, store: memoryStore()}
}

func (p *played) head() *Head {
	pause := func(ctx context.Context, d time.Duration) error {
		select {
		case <-time.After(d):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	e := Engine{
		OpenTelling: func(ctx context.Context, c EngineChoice, _ func(string)) (Session, error) {
			s := &playedSession{EngineChoice: c, model: cmp.Or(c.Model, "usual"), mode: cmp.Or(c.PermissionMode, "manual"), key: cmp.Or(c.Resume, "key of "+c.Conversation)}
			p.mu.Lock()
			p.opened = append(p.opened, s)
			p.mu.Unlock()
			if err := pause(ctx, p.opening); err != nil {
				p.closes(s)
				return nil, err
			}
			return s, nil
		},
		Chosen: func(s Session) (string, string) {
			p.mu.Lock()
			defer p.mu.Unlock()
			return s.(*playedSession).model, "medium"
		},
		Send: func(ctx context.Context, s Session, _ EngineMessage) <-chan Event {
			out := make(chan Event)
			go func() {
				defer close(out)
				if pause(ctx, p.word) == nil {
					p.mu.Lock()
					model := s.(*playedSession).model
					p.mu.Unlock()
					out <- Event{Kind: TextPiece, Text: model}
				}
				out <- Event{Kind: Finished}
			}()
			return out
		},
		SetMode: func(_ context.Context, s Session, mode string) error {
			p.mu.Lock()
			defer p.mu.Unlock()
			s.(*playedSession).mode = mode
			return nil
		},
		Cancel:  func(Session) error { return nil },
		Key:     func(s Session) string { return s.(*playedSession).key },
		Resumed: func(s Session) bool { return s.(*playedSession).Resume != "" },
		Close:   func(s Session) { p.closes(s.(*playedSession)) },
	}
	if p.settable {
		e.SetModel = func(ctx context.Context, s Session, model, _ string) error {
			if err := pause(ctx, p.setting); err != nil {
				return err
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.stubborn {
				return errors.New("It cannot.")
			}
			p.set = append(p.set, model)
			s.(*playedSession).model = model
			return nil
		}
	}
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory, Engine: e, Store: p.store, Start: func() EngineChoice { return EngineChoice{Engine: "fake"} }})
	return h
}

func (p *played) closes(s *playedSession) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s.closed = true
}

// openings is how many sessions were opened, and the names of those that are open.
func (p *played) openings() (n int, open []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.opened {
		if !s.closed {
			open = append(open, s.Conversation)
		}
	}
	return len(p.opened), open
}

func (p *played) is(t *testing.T, opened int, open ...string) {
	t.Helper()
	slices.Sort(open)
	eventually(t, "the right sessions are open", func() bool {
		_, now := p.openings()
		slices.Sort(now)
		return slices.Equal(now, open)
	})
	if n, _ := p.openings(); n != opened {
		t.Errorf("%d sessions were opened, not %d", n, opened)
	}
}

// says sends a message and checks who answers, and that Marshal adds next to nothing to the
// delay of the engine itself.
func (p *played) says(t *testing.T, h *Head, m Message, model string, engine time.Duration) (id string, starting bool) {
	t.Helper()
	began, first, answer := time.Now(), time.Duration(0), ""
	m.Text = "One"
	for ev := range h.Take(t.Context(), m) {
		id = ev.Conversation
		switch {
		case ev.Kind == Failed:
			t.Fatal(ev.Text)
		case ev.Kind == TextPiece:
			first, answer = cmp.Or(first, time.Since(began)), answer+ev.Text
		case strings.HasPrefix(ev.Text, "Starting "):
			starting = true
		}
	}
	if answer != model {
		t.Errorf("%q answered, not %q", answer, model)
	}
	if first > engine+allowed {
		t.Errorf("the first word came after %v, and the engine itself needs %v", first, engine)
	}
	return id, starting
}

// ready is long enough for one opening.
func (p *played) ready() { time.Sleep(p.opening + 100*time.Millisecond) }

// The engine that waits follows the choice of another model, so the first message with it
// waits for no start.
func TestTheWaitingEngineFollowsTheChoice(t *testing.T) {
	t.Parallel() // they mostly sleep
	other := Message{Engine: "fake", Model: "other", Effort: "low"}
	t.Run("set while it is open", func(t *testing.T) {
		t.Parallel()
		p := newPlayed(true)
		h := p.head()
		defer h.Close()
		h.Prepare(Message{})
		p.ready()
		h.PrepareFor(other)
		id, starting := p.says(t, h, other, "other", p.word) // at once after the click
		if p.is(t, 1, id); starting {
			t.Error("a start was told")
		}
		h.PrepareFor(Message{}) // for the next one, which has nothing to do with it
		p.ready()
		next, _ := p.says(t, h, Message{}, "usual", p.word)
		p.is(t, 2, id, next)
	})
	t.Run("set without a word before", func(t *testing.T) {
		t.Parallel()
		p := newPlayed(true)
		h := p.head()
		defer h.Close()
		h.Prepare(Message{})
		p.ready()
		id, starting := p.says(t, h, other, "other", p.word)
		if p.is(t, 1, id); starting {
			t.Error("a start was told")
		}
	})
	t.Run("set while it opens", func(t *testing.T) {
		t.Parallel()
		p := newPlayed(true)
		h := p.head()
		defer h.Close()
		h.Prepare(Message{})
		time.Sleep(p.opening / 2)
		h.PrepareFor(Message{Engine: "fake", Model: "third"})
		h.PrepareFor(other)
		id, _ := p.says(t, h, other, "other", p.opening/2+p.word)
		p.is(t, 1, id)
	})
	t.Run("opened anew", func(t *testing.T) {
		t.Parallel()
		p := newPlayed(false)
		h := p.head()
		defer h.Close()
		h.Prepare(Message{})
		p.ready()
		h.PrepareFor(other)
		h.Prepare(Message{}) // the end of a reply elsewhere does not take the choice back
		p.ready()
		id, starting := p.says(t, h, other, "other", p.word)
		if p.is(t, 2, id); starting {
			t.Error("a start was told")
		}
	})
	t.Run("the engine does not take it", func(t *testing.T) {
		t.Parallel()
		p := newPlayed(true)
		p.stubborn = true
		h := p.head()
		defer h.Close()
		h.Prepare(Message{})
		p.ready()
		h.PrepareFor(other)
		p.ready()
		id, _ := p.says(t, h, other, "other", p.word)
		p.is(t, 2, id)
	})
}

// A mode that was chosen in one window without a message does not hold for a message from
// another window, which shows the mode of before. A message that names it gets it at once.
func TestAModeIsNotSetBeforeAMessageBringsIt(t *testing.T) {
	t.Parallel() // they mostly sleep
	p := newPlayed(true)
	h := p.head()
	defer h.Close()
	in := func(want string) {
		t.Helper()
		p.mu.Lock()
		defer p.mu.Unlock()
		if now := p.opened[0].mode; now != want {
			t.Errorf("it answered in the mode %q, not %q", now, want)
		}
	}
	h.Prepare(Message{})
	p.ready()
	h.PrepareFor(Message{Engine: "fake", Model: "other", PermissionMode: "free"})
	id, _ := p.says(t, h, Message{Engine: "fake", Model: "other"}, "other", p.word)
	in("manual")
	h.PrepareFor(Message{Conversation: id, PermissionMode: "free"})
	p.says(t, h, Message{Conversation: id}, "other", p.word)
	in("manual")
	h.PrepareFor(Message{Conversation: id, PermissionMode: "free"})
	p.says(t, h, Message{Conversation: id, PermissionMode: "free"}, "other", p.word)
	in("free")
	p.is(t, 1, id)
}

// Marshal opens the engine first and knows no model yet. Two seconds later the user sends a
// message, with the usual model or with another one.
func TestAMessageTwoSecondsAfterTheStart(t *testing.T) {
	t.Parallel() // they mostly sleep
	for _, model := range []string{"usual", "other"} {
		p := newPlayed(true)
		p.opening = 1500 * time.Millisecond
		h := p.head()
		h.Prepare(Message{Engine: "fake"})
		time.Sleep(2 * time.Second)
		id, starting := p.says(t, h, Message{Engine: "fake", Model: model, Effort: "medium"}, model, p.word)
		if p.is(t, 1, id); starting {
			t.Error("a start was told")
		}
		h.Close()
	}
}

// An earlier conversation that is opened again has its engine before the next message, in the
// engine's own session of it.
func TestAReopenedConversationHasItsEngine(t *testing.T) {
	t.Parallel() // they mostly sleep
	p := newPlayed(true)
	h := p.head()
	var ids []string
	for range 2 {
		id, _ := p.says(t, h, Message{Engine: "fake", Model: "other"}, "other", p.opening+p.word)
		ids = append(ids, id)
	}
	h.Close()

	h = p.head()
	h.PrepareFor(Message{Conversation: ids[0]})
	h.PrepareFor(Message{Conversation: ids[0]}) // the other window
	p.ready()
	if _, starting := p.says(t, h, Message{Conversation: ids[0]}, "other", p.word); starting {
		t.Error("a start was told")
	}
	p.is(t, 3, ids[0])
	if s := p.opened[2]; s.Resume != "key of "+ids[0] {
		t.Errorf("it goes on in %q", s.Resume)
	}

	// Another model is chosen there: in the open session, and nothing is started.
	must(t, h.SetVoices(ids[0], Voice{Engine: "fake", Model: "third"}, nil))
	if _, starting := p.says(t, h, Message{Conversation: ids[0]}, "third", p.word); starting {
		t.Error("a start was told")
	}
	p.is(t, 3, ids[0])

	// Of those that were only looked at one stays, and never at the cost of one in use.
	h.PrepareFor(Message{Conversation: ids[1]})
	p.ready()
	p.is(t, 4, ids...)
	third, _ := p.says(t, h, Message{}, "usual", p.opening+p.word)
	h.Close()
	h = p.head()
	for _, id := range append(ids, third) {
		h.PrepareFor(Message{Conversation: id})
		p.ready()
	}
	p.is(t, 8, third)
	h.Unprepare() // another account was chosen, say
	p.ready()
	p.is(t, 9, third)

	// Nothing is left of one that is removed or left while it opens.
	h.PrepareFor(Message{Conversation: ids[0]})
	time.Sleep(p.opening / 2)
	must(t, h.Delete(ids[0]))
	p.ready()
	p.is(t, 10)
	h.PrepareFor(Message{Conversation: ids[1]})
	time.Sleep(p.opening / 2)
	began := time.Now()
	if h.Close(); time.Since(began) > allowed {
		t.Errorf("closing waited %v", time.Since(began))
	}
	p.is(t, len(p.opened))
}

// Without a way to set the model, the engine is opened anew when the model is chosen, also
// when that is while a reply runs, and never twice at once in one session of the engine.
func TestAModelChosenInAConversationIsOpenedThen(t *testing.T) {
	t.Parallel() // they mostly sleep
	p := newPlayed(false)
	p.word = 300 * time.Millisecond
	h := p.head()
	defer h.Close()
	id, _ := p.says(t, h, Message{}, "usual", p.opening+p.word)
	events := h.Take(t.Context(), Message{Conversation: id, Text: "Two"})
	until(t, events, Progress)
	must(t, h.SetVoices(id, Voice{Engine: "fake", Model: "other"}, nil))
	rest(t, events)
	p.ready()
	if _, starting := p.says(t, h, Message{Conversation: id}, "other", p.word); starting {
		t.Error("a start was told")
	}
	p.is(t, 2, id)
	if p.opened[1].Resume != p.opened[0].key {
		t.Error("it does not go on in the engine's session")
	}
	// The mind is changed while the engine opens: the message does not get the wrong one.
	must(t, h.SetVoices(id, Voice{Engine: "fake", Model: "third"}, nil))
	time.Sleep(p.opening / 2)
	must(t, h.SetVoices(id, Voice{Engine: "fake", Model: "fourth"}, nil))
	p.says(t, h, Message{Conversation: id}, "fourth", p.opening+p.word)
	p.is(t, 4, id)
}

// A message that is stopped while the model is being set does not leave the session taken
// for one with the old model or the new one.
func TestStopWhileTheModelIsSet(t *testing.T) {
	t.Parallel() // they mostly sleep
	p := newPlayed(true)
	h := p.head()
	defer h.Close()
	id, _ := p.says(t, h, Message{Engine: "fake", Model: "first"}, "first", p.opening+p.word)
	p.setting = 200 * time.Millisecond
	events := h.Take(t.Context(), Message{Conversation: id, Text: "Two", Model: "other"})
	first := until(t, events, Progress)[0]
	time.Sleep(p.setting / 2)
	h.StopTurn(id, first.Turn)
	rest(t, events)
	p.says(t, h, Message{Conversation: id, Model: "first"}, "first", p.setting+p.word)
	if p.is(t, 1, id); !slices.Equal(p.set, []string{"first"}) {
		t.Errorf("set to %q", p.set)
	}
}

// After the two of one engine changed places, the second is told who leads now: it goes on in
// a session that was told another lead.
func TestTheSecondKnowsWhoLeadsAfterASwap(t *testing.T) {
	for _, restart := range []bool{false, true} {
		d := newDuo()
		h := connected(d.Needs)
		both := func(m Message, n int) string {
			events := h.Take(context.Background(), m)
			text := d.speaks(t, "second a", n, "y")
			d.speaks(t, "lead a", n, "x")
			rest(t, events)
			return text
		}
		contains(t, both(Message{Text: "One", Engine: "a", Model: "a1", Second: &Voice{Engine: "a", Model: "a2"}}, 1), "A (A1) leads: it is the Marshal", "memory folder")
		id := func() string { all, _ := h.Conversations(); return all[0].ID }()
		contains(t, both(Message{Conversation: id, Text: "Two"}, 2), "you speak to A (A1), which leads")
		swap(t, h, id)
		if restart {
			h.Close()
			h = connected(d.Needs)
		}
		text := both(Message{Conversation: id, Text: "Three"}, 3)
		if contains(t, text, "you speak to A (A2), which leads and does the work, and not to the user, whatever was said about that before", "memory folder"); strings.Contains(text, "is the Marshal of the project") {
			t.Error("it did not go on in its session, so this proves nothing")
		}
		h.Close()
	}
}
