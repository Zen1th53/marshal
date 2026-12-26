package terminal

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	atOnce = 250 * time.Millisecond // the longest that anything may take to the screen
	apart  = 300 * time.Millisecond // so a piece that comes with the next one is too late
)

// film keeps when each text was painted for the first time.
type film struct {
	mu     sync.Mutex
	frames []shot
}

type shot struct {
	at   time.Time
	text string
}

func (s *seat) films() *film {
	f := &film{}
	s.glass.mu.Lock()
	defer s.glass.mu.Unlock()
	s.glass.each = func(at time.Time, text string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.frames = append(f.frames, shot{at, text})
	}
	return f
}

// first is when a text was painted first since a moment.
func (f *film) first(what string, since time.Time) (time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, one := range f.frames {
		if !one.at.Before(since) && strings.Contains(one.text, what) {
			return one.at, true
		}
	}
	return time.Time{}, false
}

func (f *film) never(t *testing.T, what string) {
	t.Helper()
	if _, was := f.first(what, time.Time{}); was {
		t.Errorf("%q was on the screen", what)
	}
}

// streams sends pieces one by one and then many at once, and measures when each is painted.
func (s *seat) streams(f *film, to chan<- Event, like Event) {
	s.t.Helper()
	send := func(piece string) time.Time {
		e := like
		e.Kind, e.Text = TextPiece, piece+" "
		at := time.Now() // before it is taken: waiting for that counts too
		to <- e
		return at
	}
	painted := func(piece string, sent time.Time) {
		s.t.Helper()
		if at, was := f.first(piece, sent); !was {
			s.t.Errorf("%s was not painted", piece)
		} else if late := at.Sub(sent); late > atOnce {
			s.t.Errorf("%s was painted after %v", piece, late)
		}
	}
	sent := map[string]time.Time{}
	for i := range 6 {
		piece := fmt.Sprintf("piece%d", i)
		sent[piece] = send(piece)
		time.Sleep(apart)
	}
	for piece, at := range sent {
		painted(piece, at)
	}
	var last string
	var at time.Time
	for i := range 40 { // as a short answer comes
		last = fmt.Sprintf("burst%d", i)
		at = send(last)
	}
	time.Sleep(apart)
	painted(last, at)
}

// Every piece of a reply is painted when it comes: not with the next one, not at the next
// beat of the moving line, and not at the end.
func TestPiecesArePaintedWhenTheyCome(t *testing.T) {
	run := func(name string, do func(*testing.T)) {
		t.Run(name, func(t *testing.T) { t.Parallel(); do(t) })
	}
	run("one model", func(t *testing.T) {
		w, needs := joined()
		s := sit(t, needs)
		s.say(w, "Count")
		s.streams(s.films(), w.stream, Event{})
		s.ends(w, Event{Kind: Finished})
	})
	run("nothing moves", func(t *testing.T) {
		w, needs := joined()
		needs.Settings.Look = func(context.Context) <-chan Look {
			looks := make(chan Look, 1)
			looks <- Look{Still: true, StatusLine: usualLine}
			return looks
		}
		s := sit(t, needs)
		s.say(w, "Count")
		s.streams(s.films(), w.stream, Event{})
		s.ends(w, Event{Kind: Finished})
	})
	run("a long conversation", func(t *testing.T) {
		w, needs := joined()
		s := sit(t, needs)
		s.say(w, "Count")
		for range 5 { // 170 KB, and the last 34 KB of it still grow
			w.stream <- Event{Kind: Activity, Title: "Read a.md", State: ActivityDone}
			w.stream <- Event{Kind: TextPiece, Text: strings.Repeat("Some **words** of a `long` reply.\n\n", 1000)}
		}
		s.streams(s.films(), w.stream, Event{})
		s.ends(w, Event{Kind: Finished})
	})
	run("two models", func(t *testing.T) {
		w, needs, _, _ := two()
		s := sit(t, needs)
		s.add()
		s.say(w, "Count")
		f := s.films()
		w.stream <- Event{Kind: Thinking, On: true}
		s.streams(f, w.stream, Event{Second: true})
		s.ends(w, Event{Kind: Finished, Second: true}, Event{Kind: Finished})
	})
	run("another window's", func(t *testing.T) {
		_, needs := joined()
		events := make(chan Event)
		needs.Follow = func(context.Context, string) (<-chan Event, bool) { return events, true }
		needs.OpenConversation = func(context.Context, string) ([]Past, error) {
			return []Past{{FromUser: true, Text: "Now", Running: true}}, nil
		}
		s := sit(t, needs)
		s.menu("Conversations")
		s.tap("Fix the date")
		s.sees("[ Actions ]")
		s.sees("Now")
		s.streams(s.films(), events, Event{})
		events <- Event{Kind: Finished}
		close(events)
		s.sees("Ready")
	})
}

// From Send to the last word there is always a word for what happens, at once, and it is
// never that an engine thinks before it does.
func TestTheWordsFromSendToTheEnd(t *testing.T) {
	w, needs := joined()
	needs.ProgressInReply = true
	reached := make(chan struct{})
	send := needs.Send
	needs.Send = func(ctx context.Context, m Message) <-chan Event {
		out := send(ctx, m)
		<-reached // whoever takes the message needs a while
		return out
	}
	s := sit(t, needs)
	f := s.films()
	step := func(want string, do func()) {
		t.Helper()
		began := time.Now()
		do()
		s.sees(want)
		if at, _ := f.first(want, began); at.Sub(began) > atOnce {
			t.Errorf("%q was painted after %v", want, at.Sub(began))
		}
	}
	tell := func(e Event) func() { return func() { w.stream <- e } }

	s.say(w, "Count")
	s.sees("Sending your message")
	s.show("SENT")
	step("Waiting for the first word", func() { close(reached); w.stream <- Event{Kind: Thinking, On: true} })
	step("Starting Claude Code", tell(Event{Kind: Progress, Text: "Starting Claude Code."}))
	step("Waiting for the first word", tell(Event{Kind: Thinking, On: true}))
	s.loses("Starting Claude Code")
	s.loses("Sending your message")
	step("Waiting for the first word", tell(Event{Kind: Note, Text: "It knows what was said before."}))
	s.show("WAITING")
	f.never(t, "Thinking")
	f.never(t, "Working")
	f.never(t, "Writing")
	step("Thinking", tell(Event{Kind: Thinking, On: true, Text: "Hm, numbers"}))
	s.sees("Hm, numbers")
	step("Working", tell(Event{Kind: Activity, Title: "Read a.md", State: ActivityStarted}))
	step("Writing", tell(Event{Kind: TextPiece, Text: "One."}))
	step("Working", func() { s.pass(pause) }) // a text that does not go on is not being written
	step("Thinking", tell(Event{Kind: Thinking, On: true}))
	step("Starting Engine Two", tell(Event{Kind: Progress, Text: "Starting Engine Two."})) // after a limit
	step("Waiting for the first word", tell(Event{Kind: Thinking, On: true}))
	s.ends(w, Event{Kind: TextPiece, Text: "Two."}, Event{Kind: Finished})
}

// A worker that begins elsewhere is there with the signal, not at the next look.
func TestWorkIsFollowedWithTheSignal(t *testing.T) {
	_, needs := joined()
	changed := make(chan struct{})
	events := make(chan Event)
	var mu sync.Mutex
	var jobs []WorkJob
	needs.Changed = func(context.Context) <-chan struct{} { return changed }
	needs.Work.Jobs = func() []WorkJob { mu.Lock(); defer mu.Unlock(); return jobs }
	needs.Work.Watch = func(context.Context, string) (<-chan Event, bool) { return events, true }
	s := sit(t, needs)
	s.sees("Ready")
	f := s.films()
	time.Sleep(100 * time.Millisecond) // the look at the start is over; the next comes after two seconds
	mu.Lock()
	jobs = []WorkJob{{ID: "j", What: "build", Title: "Weed"}}
	mu.Unlock()
	began := time.Now()
	changed <- struct{}{}
	s.sees("1 at work")
	if at, _ := f.first("1 at work", began); at.Sub(began) > atOnce {
		t.Errorf("it was there after %v", at.Sub(began))
	}
	close(events)
}
