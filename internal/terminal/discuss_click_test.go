package terminal

import (
	"context"
	"testing"
)

const (
	plainly  = "[ with the adviser ▾ ]"
	discussn = "[ discuss with the adviser ▾ ]"
)

// discussIt is the one click at the message: the choice opens and it is chosen.
func (s *seat) discussIt() {
	s.t.Helper()
	s.tap(plainly, "[ discuss with the adviser ]")
	s.sees(discussn)
}

// One click at the message asks for a discussion about it. It counts for this message
// only; the next one goes as usual.
func TestDiscussThisMessage(t *testing.T) {
	w, needs, _, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.discussIt()
	if m := s.say(w, "first"); !m.Discuss || m.To != Both || m.Second.ModelID != "swift" {
		t.Fatalf("sent %+v", m)
	}
	s.sees(plainly)
	s.ends(w, Event{Kind: Finished}, Event{Kind: Finished, Second: true})
	if m := s.say(w, "second"); m.Discuss || m.To != Both {
		t.Fatalf("the next one: %+v", m)
	}
	s.ends(w, Event{Kind: Finished}, Event{Kind: Finished, Second: true})
}

// Another choice takes it back, and so does taking the adviser away.
func TestDiscussIsTakenBack(t *testing.T) {
	for name, takeBack := range map[string]func(*seat){
		"another choice": func(s *seat) { s.tap(discussn, "[ only Large ]"); s.sees("[ only Large ▾ ]") },
		"the plain one":  func(s *seat) { s.tap(discussn, "[ with the adviser ]"); s.sees(plainly) },
		"no adviser": func(s *seat) {
			s.menu("Model and effort")
			s.tap("[ Remove ]", "[ Close ]")
			s.gone(discussn)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, needs, _, _ := two()
			s := sit(t, needs)
			s.sees("Engine One Large")
			s.add()
			s.discussIt()
			takeBack(s)
			if m := s.say(w, "first"); m.Discuss {
				t.Fatalf("sent %+v", m)
			}
			s.ends(w, Event{Kind: Finished})
		})
	}
}

// The keyboard reaches it too: it is the second of the four.
func TestDiscussByKeys(t *testing.T) {
	w, needs, _, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.tap(plainly)
	s.sees("[●with the adviser ]")
	s.press("\x1b[B")
	s.sees("[●discuss with the adviser ]")
	s.press("\r")
	s.sees(discussn)
	if m := s.say(w, "first"); !m.Discuss {
		t.Fatalf("sent %+v", m)
	}
	s.ends(w, Event{Kind: Finished}, Event{Kind: Finished, Second: true})
}

// A message that waits for the end of a reply keeps what was asked for it, and what is
// written after it does not have it.
func TestDiscussAWaitingMessage(t *testing.T) {
	w, needs, _ := queuedElsewhere()
	kept := make(chan Message, 4)
	_, pair, _, _ := two()
	needs.Two, needs.Engines = pair.Two, pair.Engines
	add := needs.Queue.Add
	needs.Queue.Add = func(ctx context.Context, m Message) error { kept <- m; return add(ctx, m) }
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.say(w, "first")
	w.stream <- Event{Kind: TextPiece, Conversation: "c9", Text: "Hm."}
	s.sees("Hm.")
	s.press("early")
	s.discussIt()
	s.tap("[ Later ]")
	if m := <-kept; !m.Discuss || m.Text != "early" {
		t.Fatalf("kept %+v", m)
	}
	s.sees(plainly)
	s.press("later")
	s.sees("later")
	s.tap("[ Later ]")
	if m := <-kept; m.Discuss || m.Text != "later" {
		t.Fatalf("kept %+v", m)
	}
}

// Advice that is passed on to the lead alone asks for no discussion, and leaves what is
// chosen for the message in the box as it is.
func TestActingOnAdviceDoesNotDiscuss(t *testing.T) {
	w, needs, _, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.say(w, "first")
	s.ends(w, Event{Kind: TextPiece, Text: "Yes."}, Event{Kind: TextPiece, Second: true, Text: "Dig by the fence."},
		Event{Kind: Finished}, Event{Kind: Finished, Second: true, Facts: Facts{TokensOut: 3}})
	s.discussIt()
	s.tap("[ Let the lead act on this ]")
	m := <-w.sent
	<-w.turn
	if m.Discuss || m.To != OnlyLead {
		t.Fatalf("sent %+v", m)
	}
	s.sees(discussn)
	s.ends(w, Event{Kind: Finished})
}

// What is chosen is seen in the narrowest window that shows the choice at all.
func TestDiscussIsSeenInANarrowWindow(t *testing.T) {
	_, needs, _, _ := two()
	for _, discuss := range []bool{false, true} {
		for _, cols := range []int{30, 45, 60} {
			frame(needs, cols, 14, func(w *window) {
				w.engines, w.choice, _ = needs.Engines(context.Background())
				w.second, w.discuss = swift, discuss
				w.draft.Set("x")
				w.paint()
				for y := range 14 {
					for x := range cols {
						if w.frame.At(x, y) == recipients {
							return
						}
					}
				}
				t.Errorf("%d columns, discuss %t:\n%s", cols, discuss, frameWords(w))
			})
		}
	}
}
