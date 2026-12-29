package terminal

import (
	"context"
	"strings"
	"testing"
	"time"
)

// What Marshal says under a reply that was sent from here stands there also when it was said
// a moment before the reply had ended.
func TestALineOfMarshalsUnderAReplyOfThisWindow(t *testing.T) {
	b, w, s := together(t)
	defer close(b.news)
	s.over(w)
	s.open("Fix the date")
	s.sees("First words.")
	s.say(w, "Take the rule out")
	w.stream <- Event{Kind: TextPiece, Conversation: "c2", Text: "I hold."}
	s.sees("I hold.")
	b.set(nil, append(b.past[:2:2], Past{FromUser: true, Text: "Take the rule out"},
		Past{Pieces: inOne("I hold."), After: []string{"Marshal sees no change in the folder."}})...)
	b.news <- News{Kind: Remarked, Conversation: "c2"}
	s.ends(w, Event{Kind: Finished})
	s.sees("Marshal sees no change in the folder.")
	if text := s.glass.text(); strings.Count(text, "I hold.") != 1 || strings.Index(text, "I hold.") > strings.Index(text, "Marshal sees no change") {
		t.Fatal(text)
	}
}

const unchanged = "Marshal sees no change in the folder."

// once takes it that the window shows what was said once, and every one of before once above
// it.
func (s *seat) once(what string, before ...string) {
	s.t.Helper()
	text := s.glass.text()
	if strings.Count(text, what) != 1 {
		s.t.Fatalf("%q does not stand there once:\n%s", what, text)
	}
	for _, b := range before {
		if strings.Count(text, b) != 1 || strings.Index(text, b) > strings.Index(text, what) {
			s.t.Fatalf("%q does not stand once above %q:\n%s", b, what, text)
		}
	}
}

// discussing is "c2" with a lead and an adviser, as it is saved: the line stands on the last
// reply of its turn. saved makes the turn that was sent from here the last one.
func discussing(t *testing.T) (b *both, w *world, s *seat, saved func(order string, after ...string)) {
	w, needs, _, _ := two()
	b = &both{news: make(chan News), past: []Past{{FromUser: true, Text: "Before", Second: swift}, {Pieces: inOne("First words.")}}}
	needs.News = func(context.Context) <-chan News { return b.news }
	needs.OpenConversation = func(_ context.Context, id string) ([]Past, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if id == "c1" {
			return []Past{{FromUser: true, Text: "Something else"}}, nil
		}
		return b.past, nil
	}
	saved = func(order string, after ...string) {
		lead := Choice{EngineID: "one", ModelID: "large"}
		b.set(nil, append(b.past[:2:2], Past{FromUser: true, Text: order, Second: swift},
			Past{By: lead, Pieces: inOne("I hold.")},
			Past{By: swift, BySecond: true, Pieces: inOne("Agreed, hold."), After: after})...)
	}
	return b, w, sit(t, needs), saved
}

// The line comes after a discussion: it stands once, below both replies, and both stay.
func TestMarshalsLineBelowADiscussion(t *testing.T) {
	b, w, s, saved := discussing(t)
	defer close(b.news)
	s.over(w)
	s.open("Fix the date")
	s.sees("First words.")
	if m := s.say(w, "Take the rule out"); m.Second.EngineID != "two" {
		t.Fatalf("the second model was not asked: %+v", m)
	}
	w.stream <- Event{Kind: TextPiece, Conversation: "c2", Text: "I hold."}
	w.stream <- Event{Kind: TextPiece, Conversation: "c2", Second: true, Text: "Agreed, hold."}
	s.sees("Agreed, hold.")
	saved("Take the rule out", unchanged)
	b.news <- News{Kind: Remarked, Conversation: "c2"}
	s.ends(w, Event{Kind: Finished}, Event{Kind: Finished, Second: true})
	s.sees(unchanged)
	s.once(unchanged, "I hold.", "Agreed, hold.")
	s.sees("[ with the adviser ▾ ]")
}

// In a new conversation the line can come after the end of the reply, and be told twice.
func TestMarshalsLineAfterTheEndOfANewConversation(t *testing.T) {
	b, w, s := together(t)
	defer close(b.news)
	s.over(w)
	// The turn is saved with its end; Marshal's line comes to it later.
	b.set(nil, Past{FromUser: true, Text: "Take the rule out"}, Past{Pieces: inOne("I hold.")})
	s.say(w, "Take the rule out")
	s.ends(w, Event{Kind: TextPiece, Conversation: "c2", Text: "I hold."}, Event{Kind: Finished})
	s.gone(unchanged)
	b.set(nil, Past{FromUser: true, Text: "Take the rule out"}, Past{Pieces: inOne("I hold."), After: []string{unchanged}})
	for range 2 {
		b.news <- News{Kind: Remarked, Conversation: "c2"}
	}
	s.sees(unchanged)
	s.press("next words")
	s.sees("next words")
	s.once(unchanged, "I hold.")
}

// A line of a conversation that is not on the screen is not put under another one.
func TestMarshalsLineOfAConversationOutOfSight(t *testing.T) {
	b, _, s := together(t)
	defer close(b.news)
	s.open("Name the project")
	s.sees("Something else")
	b.set(nil, Past{FromUser: true, Text: "Before"}, Past{Pieces: inOne("I hold."), After: []string{unchanged}})
	b.news <- News{Kind: Remarked, Conversation: "c2"}
	s.pass(time.Second)
	s.press("still here")
	s.sees("still here")
	s.gone(unchanged)
	s.open("Fix the date")
	s.sees(unchanged)
	s.once(unchanged, "I hold.")
}

// An order that waited goes out at the end of the reply, before the line can be read. The
// line waits for the end of that next reply, and then stands under its own turn.
func TestMarshalsLineWhileAnOrderWaited(t *testing.T) {
	b, w, s := together(t)
	defer close(b.news)
	s.over(w)
	s.open("Fix the date")
	s.sees("First words.")
	s.say(w, "Take the rule out")
	w.stream <- Event{Kind: TextPiece, Conversation: "c2", Text: "I hold."}
	s.sees("I hold.")
	s.press("Then the gate\r")
	s.sees("Then the gate")
	first := append(b.past[:2:2], Past{FromUser: true, Text: "Take the rule out"}, Past{Pieces: inOne("I hold."), After: []string{unchanged}})
	b.set(nil, append(first, Past{FromUser: true, Text: "Then the gate", Running: true})...)
	b.news <- News{Kind: Remarked, Conversation: "c2"}
	old := w.stream
	w.stream = make(chan Event)
	old <- Event{Kind: Finished}
	close(old)
	if m := <-w.sent; m.Text != "Then the gate" {
		t.Fatalf("went out: %q", m.Text)
	}
	<-w.turn
	w.stream <- Event{Kind: TextPiece, Conversation: "c2", Text: "The gate is shut."}
	s.sees("The gate is shut.")
	b.set(nil, append(first, Past{FromUser: true, Text: "Then the gate"}, Past{Pieces: inOne("The gate is shut.")})...)
	s.ends(w, Event{Kind: Finished})
	s.sees(unchanged)
	s.once(unchanged, "I hold.")
	if text := s.glass.text(); strings.Index(text, unchanged) > strings.Index(text, "The gate is shut.") || strings.Count(text, "The gate is shut.") != 1 {
		t.Fatal(text)
	}
}

// Where Marshal keeps what waits and sends it itself, the line stands under its turn while the
// reply to the next order is coming, whether it is told before this window's reply ends or after.
func TestMarshalsLineWhileAnOrderKeptByMarshalRuns(t *testing.T) {
	for name, toldFirst := range map[string]bool{"told before the end": true, "told after the end": false} {
		t.Run(name, func(t *testing.T) {
			b, w, s := together(t)
			defer close(b.news)
			kept := make(chan string, 1)
			s.within(func(win *window) bool {
				win.needs.Queue = connectedQueue()
				win.needs.Queue.List = func(context.Context, string) ([]Queued, error) { return nil, nil }
				win.needs.Queue.Add = func(_ context.Context, m Message) error { kept <- m.Text; return nil }
				return true
			})
			s.open("Fix the date")
			s.sees("First words.")
			s.say(w, "Take the rule out")
			w.stream <- Event{Kind: TextPiece, Conversation: "c2", Text: "I hold."}
			s.sees("I hold.")
			s.press("Then the gate\r")
			if got := <-kept; got != "Then the gate" {
				t.Fatalf("kept %q", got)
			}
			next := make(chan Event)
			defer close(next)
			b.set(next, append(b.past[:2:2], Past{FromUser: true, Text: "Take the rule out"},
				Past{Pieces: inOne("I hold."), After: []string{unchanged}},
				Past{FromUser: true, Text: "Then the gate", Running: true})...)
			tell := func() {
				b.news <- News{Kind: ReplyBegan, Conversation: "c2"}
				b.news <- News{Kind: Remarked, Conversation: "c2"}
			}
			if toldFirst {
				tell()
			}
			w.stream <- Event{Kind: Finished}
			close(w.stream)
			if !toldFirst {
				tell()
			}
			next <- Event{Kind: TextPiece, Text: "The gate is shut."}
			s.sees("The gate is shut.")
			s.sees(unchanged)
			s.once(unchanged, "I hold.")
			if text := s.glass.text(); strings.Index(text, unchanged) > strings.Index(text, "▌ Then the gate") {
				t.Fatal(text)
			}
		})
	}
}

// The line is saved while its conversation is being opened: what was read may be older, so it
// is read again.
func TestMarshalsLineToldWhileItsConversationIsOpened(t *testing.T) {
	b, _, s := together(t)
	defer close(b.news)
	reading, read := make(chan struct{}), make(chan struct{})
	s.within(func(win *window) bool {
		open, first := win.needs.OpenConversation, true
		win.needs.OpenConversation = func(ctx context.Context, id string) ([]Past, error) {
			past, err := open(ctx, id)
			if first {
				first = false
				close(reading)
				<-read
			}
			return past, err
		}
		return true
	})
	s.open("Fix the date")
	<-reading
	b.set(nil, Past{FromUser: true, Text: "Before"}, Past{Pieces: inOne("I hold."), After: []string{unchanged}})
	b.news <- News{Kind: Remarked, Conversation: "c2"}
	s.pass(time.Second)
	close(read)
	s.sees(unchanged)
	s.once(unchanged, "I hold.")
}
