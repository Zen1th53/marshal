package terminal

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A pair that was chosen in the other window for a new conversation is there, when this window
// opens and when it begins a new conversation. What was chosen here since stays.
func TestAPairForTheNextConversation(t *testing.T) {
	w, needs, _, _ := two()
	var there atomic.Bool
	there.Store(true)
	needs.Two.Next = func(context.Context) Choice {
		if there.Load() {
			return swift
		}
		return Choice{}
	}
	s := sit(t, needs)
	s.sees("Engine One Large")
	if m := s.say(w, "first"); m.Second.EngineID != "two" || m.Second.ModelID != "swift" {
		t.Fatalf("sent %+v", m)
	}
	s.ends(w, Event{Kind: TextPiece, Conversation: "c1", Text: "Yes."}, Event{Kind: Finished}, Event{Kind: Finished, Second: true})
	there.Store(false)
	s.menu("New conversation")
	s.sees("A new conversation")
	if m := s.say(w, "alone"); m.Second.EngineID != "" {
		t.Fatalf("nothing was chosen for it, and sent %+v", m)
	}
	s.ends(w, Event{Kind: TextPiece, Conversation: "c2", Text: "Yes."}, Event{Kind: Finished})
	s.menu("New conversation")
	s.sees("A new conversation")
	s.add()
	if m := s.say(w, "second"); m.Second.ModelID != "swift" {
		t.Fatalf("what was chosen here is gone: %+v", m)
	}
}

// nextPair is a user for whom the other window has chosen Swift as the second model of the
// next conversation, until it takes that back.
func nextPair() (*world, Needs, *atomic.Bool) {
	w, needs, _, _ := two()
	there := new(atomic.Bool)
	there.Store(true)
	needs.Two.Next = func(context.Context) Choice {
		if there.Load() {
			return swift
		}
		return Choice{}
	}
	return w, needs, there
}

// stillComing adds an engine that has more to tell, so that the engines are asked again.
func stillComing(needs *Needs) {
	engines := needs.Engines
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, choice, err := engines(ctx)
		return append(all, Engine{ID: "three", Name: "Engine Three", Coming: true}), choice, err
	}
}

// The first list of engines is late or does not come at all, and another one is asked for
// meanwhile. The pair comes with that one.
func TestThePairComesWithALaterList(t *testing.T) {
	for name, first := range map[string]error{"late": nil, "failed": errors.New("none")} {
		t.Run(name, func(t *testing.T) {
			w, needs, _ := nextPair()
			engines := needs.Engines
			release := make(chan struct{})
			var asked atomic.Int32
			needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
				if asked.Add(1) == 1 {
					if first != nil {
						return nil, Choice{}, first
					}
					<-release
				}
				return engines(ctx)
			}
			s := sit(t, needs)
			defer close(release)
			s.sees("Ready")
			s.menu("Model and effort")
			s.sees("The second: Engine Two Swift")
			s.tap("[ Close ]")
			s.gone("[ Close ]")
			if m := s.say(w, "both"); m.Second.ModelID != "swift" {
				t.Fatalf("sent %+v", m)
			}
		})
	}
}

// Without a way to change the two models here, none is taken from the other window.
func TestNoPairThatCannotBeChanged(t *testing.T) {
	w, needs, _ := nextPair()
	needs.Two.Choose = nil
	s := sit(t, needs)
	s.sees("Engine One Large")
	if m := s.say(w, "alone"); m.Second.EngineID != "" {
		t.Fatalf("sent %+v", m)
	}
}

// The adviser button comes while the window is open. A click that was meant for what stood
// there before does not press it.
func TestAClickAsThePairComes(t *testing.T) {
	_, needs, there := nextPair()
	there.Store(false)
	stillComing(&needs)
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.pass(time.Second)
	there.Store(true)
	s.sees("[ with the adviser ▾ ]")
	s.looked = false // nobody has looked at it yet
	s.click("[ with the adviser ▾ ]")
	s.taken()
	if text := s.glass.text(); strings.Contains(text, "[ only Swift ]") {
		t.Error(text)
	}
}

// What was said about who of the two answers goes with the pair, also when the other window
// takes the pair back.
func TestAPairThatIsTakenBack(t *testing.T) {
	w, needs, there := nextPair()
	stillComing(&needs)
	s := sit(t, needs)
	s.tap("[ with the adviser ▾ ]", "[ only Swift ]")
	s.sees("[ only Swift ▾ ]")
	there.Store(false)
	s.gone("[ only Swift ▾ ]")
	s.add()
	if m := s.say(w, "whom?"); m.To != Both {
		t.Fatalf("sent %+v", m)
	}
}

// After the conversation on the screen is deleted a new one begins, with the pair that was
// chosen for it.
func TestThePairAfterADelete(t *testing.T) {
	w, needs, there := nextPair()
	there.Store(false)
	needs.DeleteConversation = func(context.Context, string) error { return nil }
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("This one.")
	there.Store(true)
	s.post(func(w *window) { w.openAbout(Conversation{ID: "c1", Title: "Name the project's parts"}) })
	s.tap("[ Delete it ]", "[ Yes, delete it ]")
	s.sees("It is deleted.")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.sees("[ with the adviser ▾ ]")
	if m := s.say(w, "both"); m.Second.ModelID != "swift" {
		t.Fatalf("sent %+v", m)
	}
}

// A swap of the two here stays, also when the engines are asked for again.
func TestASwapOfTheNextPairStays(t *testing.T) {
	w, needs, _ := nextPair()
	s := sit(t, needs)
	s.sees("[ with the adviser ▾ ]")
	s.menu("Model and effort")
	s.tap("[ Swap ]")
	s.sees("The second: Engine One Large")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.menu("Model and effort")
	s.sees("The second: Engine One Large")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	if m := s.say(w, "swapped"); m.Engine != "two" || m.Second.EngineID != "one" {
		t.Fatalf("sent %+v", m)
	}
}

// What a message was sent with stays when it did not arrive: the other window has no say
// about this conversation any more.
func TestThePairOfAFailedMessageStays(t *testing.T) {
	w, needs, there := nextPair()
	s := sit(t, needs)
	s.sees("[ with the adviser ▾ ]")
	s.say(w, "lost")
	there.Store(false)
	s.ends(w, Event{Kind: Failed, Text: "It did not arrive."}, Event{Kind: Failed, Second: true, Text: "It did not arrive."})
	s.menu("Model and effort")
	s.sees("The second: Engine Two Swift")
}

// So does the new conversation of another folder: what was chosen here for the one before
// does not count for it.
func TestThePairInAnotherFolder(t *testing.T) {
	w, needs, _ := nextPair()
	needs.Install.OpenFolder = func(context.Context, string) error { return nil }
	s := sit(t, needs)
	s.sees("[ with the adviser ▾ ]")
	s.menu("Model and effort")
	s.tap("[ Remove ]", "[ Close ]")
	s.gone("[ with the adviser ▾ ]")
	s.post(func(w *window) { w.goOnIn("elsewhere") })
	s.sees("[ with the adviser ▾ ]")
	if m := s.say(w, "both"); m.Second.ModelID != "swift" {
		t.Fatalf("sent %+v", m)
	}
}
