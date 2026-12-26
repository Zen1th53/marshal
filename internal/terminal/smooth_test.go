package terminal

import (
	"context"
	"strings"
	"testing"
	"time"
)

// block is 120 letters that stand nowhere else on the screen.
var block = strings.Repeat("ööööö ", 24)

func written(text string) int { return strings.Count(text, "ö") }

// Text that comes in blocks is written out in small steps, never far behind, and is
// complete when the reply ends.
func TestBlocksAreWrittenOut(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "Count")
	f := s.films()
	var sent []time.Time
	for range 5 {
		sent = append(sent, time.Now())
		w.stream <- Event{Kind: TextPiece, Text: block}
		time.Sleep(150 * time.Millisecond)
	}
	end := time.Now()
	s.ends(w, Event{Kind: Finished})
	f.mu.Lock()
	defer f.mu.Unlock()
	steps, before, most := 0, 0, 0
	at := map[int]time.Time{} // when so many blocks were shown
	for _, one := range f.frames {
		n := written(one.text)
		if n < before {
			t.Fatalf("%d letters after %d", n, before)
		}
		if n > before {
			steps, most = steps+1, max(most, n-before)
		}
		for i := before/120 + 1; i <= n/120; i++ {
			at[i] = one.at
		}
		before = n
	}
	t.Logf("%d steps, the largest of %d letters", steps, most)
	if steps < 30 || before != 600 {
		t.Errorf("%d steps, %d letters", steps, before)
	}
	for i, when := range sent {
		late := at[i+1].Sub(when)
		t.Logf("block %d was whole after %v", i+1, late)
		if late > 350*time.Millisecond {
			t.Errorf("block %d was whole after %v", i+1, late)
		}
	}
	if late := at[5].Sub(end); late > 100*time.Millisecond {
		t.Errorf("the text was whole %v after the end", late)
	}
}

// What ends the writing out shows all that has come, at the next painting.
func TestAllIsShownAtOnce(t *testing.T) {
	for name, do := range map[string]func(*window){
		"the reply ends":     func(w *window) { w.take(w.main, w.main.turn, Event{Kind: Finished}) },
		"the reply breaks":   func(w *window) { w.take(w.main, w.main.turn, Event{Kind: Failed, Text: "No."}) },
		"Stop":               func(w *window) { w.stop(w.main) },
		"a step comes":       func(w *window) { w.take(w.main, w.main.turn, Event{Kind: Activity, Title: "Read a.md"}) },
		"motion is off":      func(w *window) { w.style.Still = true },
		"back from a worker": func(w *window) { w.look(&talk{job: &job{}}); w.paint(); w.look(w.main) },
	} {
		t.Run(name, func(t *testing.T) {
			world, needs := joined()
			s := sit(t, needs)
			s.say(world, "Count")
			var part, whole int
			var kept string
			s.within(func(w *window) bool {
				w.take(w.main, w.main.turn, Event{Kind: TextPiece, Text: block})
				w.paint()
				part = written(s.glass.text())
				kept = w.main.entries[len(w.main.entries)-1].Text
				do(w)
				w.paint()
				whole = written(s.glass.text())
				return true
			})
			if part >= 120 || whole != 120 || kept != block {
				t.Errorf("%d letters before, %d after; kept: %q", part, whole, kept)
			}
			world.stream <- Event{Kind: Finished}
			close(world.stream)
			s.sees("Ready")
		})
	}
}

// Without motion, and in a reply that another window has begun, each block is there whole.
func TestBlocksAreShownWhole(t *testing.T) {
	whole := func(t *testing.T, f *film) {
		t.Helper()
		f.mu.Lock()
		defer f.mu.Unlock()
		most := 0
		for _, one := range f.frames {
			n := written(one.text)
			if most = max(most, n); n%120 != 0 {
				t.Fatalf("%d letters were shown", n)
			}
		}
		if most != 240 {
			t.Errorf("%d letters at the end", most)
		}
	}
	play := func(to chan<- Event) {
		for range 2 {
			to <- Event{Kind: TextPiece, Text: block}
			time.Sleep(50 * time.Millisecond)
		}
	}
	t.Run("no motion", func(t *testing.T) {
		w, needs := joined()
		s := sit(t, needs)
		s.within(func(w *window) bool { w.able.Still = true; return true })
		s.say(w, "Count")
		f := s.films()
		play(w.stream)
		s.ends(w, Event{Kind: Finished})
		whole(t, f)
	})
	t.Run("another window's", func(t *testing.T) {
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
		f := s.films()
		play(events)
		events <- Event{Kind: Finished}
		close(events)
		s.sees("Ready")
		whole(t, f)
	})
}
