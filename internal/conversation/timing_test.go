package conversation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// slowEngine needs a while to open, and tells what it was opened for.
type slowEngine struct {
	mu            sync.Mutex
	opened        []string // the conversations
	closed        int
	closing       time.Duration // how long it takes
	sent          map[string]time.Time
	model, effort string
}

const (
	openingTakes = 400 * time.Millisecond
	pieceEvery   = 60 * time.Millisecond
	soon         = 150 * time.Millisecond
)

func (e *slowEngine) engine() Engine {
	return Engine{
		OpenTelling: func(ctx context.Context, c EngineChoice, _ func(string)) (Session, error) {
			e.mu.Lock()
			e.opened = append(e.opened, c.Conversation)
			if c.Model != "" {
				e.model, e.effort = c.Model, c.Effort
			}
			e.mu.Unlock()
			select {
			case <-time.After(openingTakes):
				return "s", nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		Chosen: func(Session) (string, string) {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.model, e.effort
		},
		Send: func(context.Context, Session, EngineMessage) <-chan Event {
			out := make(chan Event)
			go func() {
				defer close(out)
				for i := range 6 {
					piece := fmt.Sprint(i, " ")
					e.mu.Lock()
					e.sent[piece] = time.Now()
					e.mu.Unlock()
					out <- Event{Kind: TextPiece, Text: piece}
					time.Sleep(pieceEvery)
				}
				out <- Event{Kind: Finished}
			}()
			return out
		},
		Cancel: func(Session) error { return nil },
		Close: func(Session) {
			time.Sleep(e.closing)
			e.mu.Lock()
			e.closed++
			e.mu.Unlock()
		},
	}
}

func slow() (*Head, *slowEngine) {
	e := &slowEngine{sent: map[string]time.Time{}, model: "usual", effort: "medium"}
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory, Engine: e.engine(), Store: memoryStore(), Start: func() EngineChoice { return EngineChoice{Engine: "fake"} }})
	return h, e
}

// timed sends a message, and tells when the first word came and whether every piece came on.
func timed(t *testing.T, h *Head, e *slowEngine, m Message) (id string, first time.Duration, starting bool) {
	t.Helper()
	began := time.Now()
	for ev := range h.Take(t.Context(), m) {
		id = ev.Conversation
		switch ev.Kind {
		case Progress:
			if !strings.HasPrefix(ev.Text, "Starting ") {
				break
			}
			starting = true
			if late := time.Since(began); late > soon {
				t.Errorf("that the engine is started was told after %v", late)
			}
		case TextPiece:
			if first == 0 {
				first = time.Since(began)
			}
			e.mu.Lock()
			late := time.Since(e.sent[ev.Text])
			e.mu.Unlock()
			if late > soon {
				t.Errorf("the piece %q was held for %v", ev.Text, late)
			}
		case Failed:
			t.Fatal(ev.Text)
		}
	}
	return id, first, starting
}

// The first message left before the engine had told its models, and the next one names them.
// It is the same model, so the engine is not started again; another one is another session.
func TestNamingWhatRunsStartsNothing(t *testing.T) {
	t.Parallel() // they mostly sleep
	h, e := slow()
	defer h.Close()
	id, first, starting := timed(t, h, e, Message{Text: "One"})
	if !starting || first < openingTakes {
		t.Fatalf("the start of the engine is not told: %v after %v", starting, first)
	}
	if _, first, starting = timed(t, h, e, Message{Conversation: id, Text: "Two", Engine: "fake", Model: "usual", Effort: "medium"}); starting || first > soon {
		t.Errorf("the engine was started again: first word after %v", first)
	}
	if _, _, starting = timed(t, h, e, Message{Conversation: id, Text: "Three"}); starting || len(e.opened) != 1 {
		t.Errorf("%d sessions, not one", len(e.opened))
	}
	if timed(t, h, e, Message{Conversation: id, Text: "Four", Engine: "fake", Model: "other", Effort: "medium"}); len(e.opened) != 2 || e.model != "other" {
		t.Errorf("the other model does not answer: %d sessions, %s", len(e.opened), e.model)
	}
}

// A prepared engine answers the first message without a start, and is told the right conversation.
func TestPreparedEngineAnswersAtOnce(t *testing.T) {
	t.Parallel() // they mostly sleep
	for _, wait := range []time.Duration{openingTakes + 100*time.Millisecond, openingTakes / 2, 0} {
		h, e := slow()
		h.Prepare(Message{})
		h.Prepare(Message{}) // only one
		time.Sleep(wait)
		id, first, starting := timed(t, h, e, Message{Text: "One", Engine: "fake", Model: "usual", Effort: "medium"})
		if left := max(0, openingTakes-wait); first > left+soon || starting != (left > 0) {
			t.Errorf("sent %v after the start: first word after %v, starting: %v", wait, first, starting)
		}
		if len(e.opened) != 1 || e.opened[0] != id {
			t.Errorf("not one session of the conversation %s: %v", id, e.opened)
		}
		h.Close()
		if e.closed != 1 {
			t.Errorf("%d sessions were closed, not one", e.closed)
		}
	}
}

// Marshal can close while the engine is being prepared, and a session nobody took is closed.
func TestPreparedEngineIsLeftBehindByNobody(t *testing.T) {
	t.Parallel() // they mostly sleep
	h, _ := slow()
	h.Prepare(Message{})
	began := time.Now()
	h.Close()
	if took := time.Since(began); took > soon {
		t.Errorf("closing waited %v for the opening", took)
	}
	h, e := slow()
	h.Prepare(Message{})
	time.Sleep(openingTakes + 100*time.Millisecond)
	if h.Close(); e.closed != 1 {
		t.Errorf("%d sessions were closed, not one", e.closed)
	}
}

// A session that was opened for what is chosen no more does not answer.
func TestUnpreparedEngineIsClosed(t *testing.T) {
	t.Parallel() // they mostly sleep
	h, e := slow()
	defer h.Close()
	h.Prepare(Message{})
	time.Sleep(openingTakes / 2)
	began := time.Now()
	if !h.Unprepare() || h.Unprepare() {
		t.Error("not one session waited")
	}
	if took := time.Since(began); took > soon {
		t.Errorf("the change waited %v for the opening", took)
	}
	h.Prepare(Message{})
	time.Sleep(openingTakes + 100*time.Millisecond)
	if !h.Unprepare() || e.closed != 1 {
		t.Errorf("%d sessions were closed, not one", e.closed)
	}
	if id, _, _ := timed(t, h, e, Message{Text: "One"}); len(e.opened) != 3 || e.opened[2] != id {
		t.Errorf("not a session of its own: %v", e.opened)
	}
}

// A message can name the model only: the effort is then still the engine's own.
func TestNamingOnlyTheModelStartsNothing(t *testing.T) {
	t.Parallel() // they mostly sleep
	h, e := slow()
	defer h.Close()
	id, _, _ := timed(t, h, e, Message{Text: "One"})
	if _, _, starting := timed(t, h, e, Message{Conversation: id, Text: "Two", Engine: "fake", Model: "usual"}); starting || len(e.opened) != 1 {
		t.Errorf("%d sessions, not one", len(e.opened))
	}
	h, e = slow()
	defer h.Close()
	h.Prepare(Message{})
	time.Sleep(openingTakes + 100*time.Millisecond)
	if id, _, starting := timed(t, h, e, Message{Text: "One", Engine: "fake", Model: "usual"}); starting || len(e.opened) != 1 || e.opened[0] != id {
		t.Errorf("the prepared session was not taken: %v", e.opened)
	}
}

// When another model is chosen than the prepared one, its start does not wait until that
// one is closed.
func TestAnotherChoiceDoesNotWaitForTheClosing(t *testing.T) {
	t.Parallel() // they mostly sleep
	h, e := slow()
	e.closing = 600 * time.Millisecond
	h.Prepare(Message{})
	time.Sleep(openingTakes + 100*time.Millisecond)
	if _, first, _ := timed(t, h, e, Message{Text: "One", Engine: "fake", Model: "other"}); first > openingTakes+soon || e.model != "other" {
		t.Errorf("%s answered after %v", e.model, first)
	}
	if h.Close(); e.closed != 2 {
		t.Errorf("%d sessions were closed, not two", e.closed)
	}
}

// A message that names another model does not wait for an opening that cannot be the right one.
func TestAnotherChoiceDoesNotWaitForTheOpening(t *testing.T) {
	t.Parallel() // they mostly sleep
	h, e := slow()
	h.Prepare(Message{Model: "usual"})
	time.Sleep(openingTakes / 4) // it has begun; one that has not is never begun
	if _, first, _ := timed(t, h, e, Message{Text: "One", Engine: "fake", Model: "other"}); first > openingTakes+soon {
		t.Errorf("the first word came after %v", first)
	}
	h.Close()
	if len(e.opened) != 2 || e.closed != 1 { // the first opening was ended, so it has no session
		t.Errorf("%d openings, %d closed", len(e.opened), e.closed)
	}
}

// The message is stopped while the prepared engine still opens. The next one in the
// conversation takes that same engine and opens none beside it.
func TestStopLeavesThePreparedEngine(t *testing.T) {
	t.Parallel() // they mostly sleep
	h, e := slow()
	defer h.Close()
	h.Prepare(Message{})
	id, last := "", Event{}
	for ev := range h.Take(t.Context(), Message{Text: "One"}) {
		if id == "" {
			id = ev.Conversation
		}
		if last = ev; strings.HasPrefix(ev.Text, "Starting ") {
			h.StopTurn(id, ev.Turn)
		}
	}
	if !last.Stopped {
		t.Fatalf("not stopped: %+v", last)
	}
	timed(t, h, e, Message{Conversation: id, Text: "Two"})
	if len(e.opened) != 1 {
		t.Errorf("%d sessions were opened, not one", len(e.opened))
	}
}

// What a prepared opening says, such as an installation, is told to the message that waits for it.
func TestTheLinesOfAPreparedOpeningAreTold(t *testing.T) {
	t.Parallel() // they mostly sleep
	said, goOn := make(chan bool), make(chan bool)
	fake := (&slowEngine{sent: map[string]time.Time{}}).engine()
	fake.OpenTelling = func(_ context.Context, _ EngineChoice, say func(string)) (Session, error) {
		say("Installing one")
		close(said)
		<-goOn
		say("Installing two")
		return "s", nil
	}
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory, Engine: fake, Store: memoryStore(), TitlesFor: func(string, string, string) (string, string) { return "Fake Code", "" }})
	defer h.Close()
	h.Prepare(Message{Engine: "fake"})
	<-said
	var lines []string
	for ev := range h.Take(t.Context(), Message{Text: "One", Engine: "fake"}) {
		if ev.Kind == Progress {
			if lines = append(lines, ev.Text); ev.Text == "Installing one" {
				close(goOn)
			}
		}
	}
	if want := []string{sendingLine, "Starting Fake Code…", "Installing one", "Installing two", waitingLine}; !slices.Equal(lines, want) {
		t.Errorf("told: %q", lines)
	}
}

// While the engine is silent the window has true words from the first moment, and hears that
// it thinks at the moment when the engine says so, not before.
func TestTrueWordsUntilTheFirstWord(t *testing.T) {
	t.Parallel() // they mostly sleep
	const silent = 300 * time.Millisecond
	var thinks, speaks time.Time
	fake := (&slowEngine{}).engine()
	fake.Send = func(context.Context, Session, EngineMessage) <-chan Event {
		out := make(chan Event)
		go func() {
			defer close(out)
			time.Sleep(silent)
			out <- Event{Kind: Note, Text: "A tool is not there."}
			time.Sleep(silent)
			thinks = time.Now()
			out <- Event{Kind: Thinking, On: true}
			time.Sleep(silent)
			speaks = time.Now()
			out <- Event{Kind: TextPiece, Text: "Hello"}
			out <- Event{Kind: Finished}
		}()
		return out
	}
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory, Engine: fake, Store: memoryStore()})
	defer h.Close()
	began, told := time.Now(), []string{}
	for ev := range h.Take(t.Context(), Message{Text: "One", Engine: "fake"}) {
		since := began
		switch {
		case ev.Text == waitingLine && len(told) == 2:
			since = began.Add(openingTakes)
		case ev.Kind == Note, ev.Kind == Progress && len(told) > 2:
			since = began.Add(openingTakes + silent)
		case ev.Kind == Thinking && ev.On:
			since = thinks
		case ev.Kind == Thinking, ev.Kind == TextPiece, ev.Kind == Finished:
			since = speaks
		}
		if late := time.Since(since); late > soon {
			t.Errorf("%s %q came %v late", ev.Kind, ev.Text, late)
		}
		word := string(ev.Kind)
		if ev.Kind == Progress {
			word = ev.Text
		}
		told = append(told, word)
	}
	want := []string{sendingLine, "Starting fake…", waitingLine, "note", waitingLine, "thinking", "thinking", "text", "finished"}
	if !slices.Equal(told, want) {
		t.Errorf("told: %q", told)
	}
}

// Every piece, thought and step is in every window by itself and at once: with one model and
// with two, at even pauses, in a burst and after a silence, while the disk is slow, while a
// question is open and while another window reads nothing.
func TestNothingIsHeldOrJoined(t *testing.T) {
	t.Parallel() // they mostly sleep
	const most = 250 * time.Millisecond
	pauses := []time.Duration{0, 10, 120, 0, 0, 0, 40, 40, 40, 700, 5, 5, 120, 0, 330, 60, 60, 60}
	for _, two := range []bool{false, true} {
		t.Run(fmt.Sprintf("two models %v", two), func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			sent := map[string]time.Time{}
			fake := (&slowEngine{}).engine()
			fake.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) { return c.Engine, nil }
			fake.Modes = func(Session) Modes {
				return Modes{List: []Mode{{ID: "plan", Name: "Plan"}, {ID: "default", Name: "Default"}}, Now: "plan"}
			}
			fake.Reads = func(string) Reading {
				return Reading{Modes: []Mode{{ID: "plan", Name: "Plan"}, {ID: "default", Name: "Default"}}, Holds: true}
			}
			fake.Answer = func(Session, string, string) error { return nil }
			fake.Send = func(_ context.Context, s Session, _ EngineMessage) <-chan Event {
				out := make(chan Event)
				go func() {
					defer close(out)
					for n, pause := range pauses {
						time.Sleep(pause * time.Millisecond)
						name := fmt.Sprint(s, " ", n, "; ")
						ev := Event{Kind: TextPiece, Text: name}
						switch {
						case n%6 == 4:
							ev = Event{Kind: Thinking, On: true, Text: name}
						case n%6 == 5:
							ev = Event{Kind: ActivityStep, Activity: Activity{ID: name, Title: name, State: ActivityDone}}
						case n == 8 && s == "lead":
							out <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Go on?", Choices: []Choice{{ID: "y", Label: "Yes"}}}}
						}
						mu.Lock()
						sent[name] = time.Now()
						mu.Unlock()
						out <- ev
					}
					out <- Event{Kind: Finished}
				}()
				return out
			}
			store := memoryStore()
			save := store.Save
			store.Save = func(r Record) error {
				mu.Lock()
				comes := len(sent) > 0
				mu.Unlock()
				if comes {
					time.Sleep(2 * most)
				}
				return save(r)
			}
			h := New()
			h.every = 20 * time.Millisecond
			h.Connect(Needs{ReplayFor: allowHistory, Engine: fake, Store: store})
			defer h.Close()

			// look reads a stream and complains of what comes late, joined or not at all.
			look := func(window string, in <-chan Event) {
				got := map[string]bool{}
				for ev := range in {
					name := ev.Text
					if ev.Kind == ActivityStep {
						name = ev.Activity.Title
					} else if ev.Kind != TextPiece && ev.Kind != Thinking || name == "" {
						continue
					}
					mu.Lock()
					at, known := sent[name]
					mu.Unlock()
					if !known || got[name] {
						t.Errorf("%s: %q is no piece as it was sent", window, name)
					} else if late := time.Since(at); late > most {
						t.Errorf("%s: %q came %v late", window, name, late)
					}
					got[name] = true
				}
				want := len(pauses)
				if two {
					want *= 2
				}
				if len(got) != want {
					t.Errorf("%s: %d pieces, not %d", window, len(got), want)
				}
			}
			m := Message{Text: "One", Engine: "lead"}
			if two {
				m.Second = &Voice{Engine: "second"}
			}
			events := h.Take(t.Context(), m)
			first := <-events
			idle, runs := h.Follow(t.Context(), first.Conversation) // it reads nothing more
			other, stillRuns := h.Follow(t.Context(), first.Conversation)
			if !runs || !stillRuns {
				t.Fatal("the turn does not run")
			}
			<-idle
			var windows sync.WaitGroup
			windows.Go(func() { look("the window that sent", events) })
			windows.Go(func() { look("another window", other) })
			windows.Wait()
		})
	}
}

// An engine that could not be prepared is opened again by the first message, which says why.
func TestFailedPreparingIsNotTheLastWord(t *testing.T) {
	t.Parallel() // they mostly sleep
	tries := 0
	fake := (&slowEngine{sent: map[string]time.Time{}}).engine()
	fake.OpenTelling = func(context.Context, EngineChoice, func(string)) (Session, error) {
		tries++
		return nil, errors.New("It is not signed in.")
	}
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory, Engine: fake, Store: memoryStore()})
	defer h.Close()
	h.Prepare(Message{Engine: "fake"})
	h.tidying.Wait()
	all := rest(t, h.Take(t.Context(), Message{Text: "One", Engine: "fake"}))
	if last := all[len(all)-1]; tries != 2 || last.Kind != Failed || last.Text != "It is not signed in." {
		t.Errorf("%d tries, %+v", tries, last)
	}
}
