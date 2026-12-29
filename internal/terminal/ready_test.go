package terminal

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

const (
	opening = time.Second            // how long the played engine takes to be open
	replies = 150 * time.Millisecond // and then to its first word
)

// played is an engine that has to be open for what a message goes to before it answers.
type played struct {
	mu   sync.Mutex
	open map[Next]chan struct{} // closed when it is open
	told []Next
}

func (p *played) begin(n Next) <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.open == nil {
		p.open = map[Next]chan struct{}{}
	}
	is, there := p.open[n]
	if !there {
		is = make(chan struct{})
		p.open[n] = is
		time.AfterFunc(opening, func() { close(is) })
	}
	return is
}

func (p *played) tells() []Next {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.told)
}

func (p *played) plays(needs *Needs) {
	needs.GetReady = func(_ context.Context, n Next) {
		p.mu.Lock()
		p.told = append(p.told, n)
		p.mu.Unlock()
		p.begin(n)
	}
	needs.Send = func(_ context.Context, m Message) <-chan Event {
		out := make(chan Event)
		go func() {
			defer close(out)
			<-p.begin(nextOf(m))
			time.Sleep(replies)
			id := m.Conversation
			if id == "" {
				id = "c9"
			}
			out <- Event{Kind: TextPiece, Conversation: id, Text: "Firstword."}
			out <- Event{Kind: Finished}
		}()
		return out
	}
}

// quick sends a message and measures the time to the first word.
func (s *seat) quick() {
	s.t.Helper()
	f := s.films()
	s.press("Now")
	s.sees("Now")
	s.pass(time.Second)
	began := time.Now()
	s.click("[ Send ]")
	s.sees("Firstword.")
	if at, _ := f.first("Firstword.", began); at.Sub(began) > replies+atOnce {
		s.t.Errorf("the first word came after %v", at.Sub(began))
	}
	s.sees("Ready")
}

// The engine is open before Send, so the first word comes as soon as the engine has it.
func TestTheEngineIsOpenBeforeSend(t *testing.T) {
	run := func(name string, do func(*testing.T)) {
		t.Run(name, func(t *testing.T) { t.Parallel(); do(t) })
	}
	run("another model in a new conversation", func(t *testing.T) {
		_, needs := permitted()
		p := &played{}
		p.plays(&needs)
		s := sit(t, needs)
		s.sees("Engine One Large")
		s.pick("Swift", "● Swift")
		time.Sleep(opening + atOnce) // the user writes
		s.quick()
		if all := p.tells(); len(all) != 1 || all[0].Conversation != "" || all[0].Lead.EngineID != "two" || all[0].Lead.ModelID != "swift" {
			t.Errorf("told %+v", all)
		}
		s.menu("New conversation") // the next one begins with it too, and nobody chose anything for it
		s.sees("A new conversation")
		s.lastHas("Swift")
		time.Sleep(atOnce)
		if all := p.tells(); len(all) != 1 {
			t.Errorf("told %+v", all)
		}
	})
	run("two seconds after the start", func(t *testing.T) {
		_, needs := permitted()
		p := &played{}
		p.plays(&needs)
		asked := make(chan struct{})
		t.Cleanup(func() { close(asked) })
		needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) { // it still tries its models
			<-asked
			return nil, Choice{}, errors.New("over")
		}
		p.begin(Next{}) // whoever opens the window opens the usual one
		s := sit(t, needs)
		time.Sleep(2 * time.Second)
		s.quick()
		if all := p.tells(); len(all) != 0 {
			t.Errorf("told %+v", all)
		}
	})
	run("a conversation that is opened again", func(t *testing.T) {
		_, needs := permitted()
		p := &played{}
		p.plays(&needs)
		s := sit(t, needs)
		s.sees("Engine One Large")
		s.menu("Conversations")
		s.tap("Fix the date")
		s.sees("This one.")
		time.Sleep(opening + atOnce)
		s.quick()
		want := Next{Conversation: "c2", Lead: Choice{EngineID: "two", ModelID: "swift", Permission: "ask"}}
		if all := p.tells(); len(all) != 1 || all[0] != want {
			t.Errorf("told %+v", all)
		}
	})
}

// While one choice is being told the user goes on choosing: the last one is told after it,
// and nothing waits for that.
func TestTheLastChoiceIsGotReady(t *testing.T) {
	_, needs := permitted()
	told, goOn := make(chan Next, 8), make(chan struct{})
	needs.GetReady = func(_ context.Context, n Next) { told <- n; <-goOn }
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.pick("Swift", "● Swift")
	if n := <-told; n.Lead.ModelID != "swift" {
		t.Fatalf("told %+v", n)
	}
	s.pick("Large", "● Large")
	s.pick("Plan Mode", "● Plan Mode")
	close(goOn)
	if n := <-told; n.Lead.EngineID != "one" || n.Lead.ModelID != "large" || n.Lead.Permission != "plan" {
		t.Fatalf("told %+v", n)
	}
	s.taken()
	if len(told) > 0 {
		t.Fatalf("told again %+v", <-told)
	}
}

// The swap reaches the engines with the right lead.
func TestSwapIsGotReady(t *testing.T) {
	w, needs, _, _ := two()
	told := make(chan Next, 8)
	needs.GetReady = func(_ context.Context, n Next) { told <- n }
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	if n := <-told; n.Lead.EngineID != "one" || n.Second.EngineID != "two" {
		t.Fatalf("told %+v", n)
	}
	s.say(w, "first")
	s.ends(w, Event{Kind: TextPiece, Second: true, Conversation: "c9", Text: "Advice."}, Event{Kind: Finished, Second: true}, Event{Kind: Finished})
	s.tap("[ Swap ]")
	if n := <-told; n.Conversation != "c9" || n.Lead.EngineID != "two" || n.Second.EngineID != "one" {
		t.Fatalf("told %+v", n)
	}
}

// When no engine is ready the page says why, and not that something went wrong with it.
func TestNoEngineIsNoFault(t *testing.T) {
	const fault = "The engines could not be listed."
	_, needs := permitted()
	needs.Engines = func(context.Context) ([]Engine, Choice, error) { return nil, Choice{}, errors.New("none") }
	states := make(chan []EngineState, 1)
	needs.EngineStates = func(context.Context) ([]EngineState, error) { return <-states, nil }
	s := sit(t, needs)
	f := s.films()
	s.menu("Model and effort")
	s.sees("One moment…")
	states <- []EngineState{{ID: "one", Name: "Engine One", Sentence: "Installed, but not signed in."}}
	s.sees("Installed, but not signed in.")
	s.sees("[ Engines and limits ]")
	s.taken()
	f.never(t, fault)
	s.show("NOT SIGNED IN")
	s.within(func(w *window) bool { w.states = nil; return true })
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.menu("Model and effort")
	states <- nil // nobody knows why
	s.sees(fault)
}

const animals = "| Animal | Legs | Where |\n|:--|--:|:-:|\n| **Dog** | 4 | `a|b` |\n| 猫 | 4 |\n| A [bird](bird.md) | 2 | x \\| y |"
