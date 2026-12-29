package terminal

import (
	"context"
	"sync"
	"testing"
	"time"
)

// marshal keeps what is chosen for the next new conversation as the real one does. Whatever
// GetReady tells for a new conversation takes the place of what another window has told, also
// when it names no second model; the first message of a new conversation uses it up. A lead
// that is named there, or in any message, is the lead of the conversations after it.
type marshal struct {
	mu           sync.Mutex
	lead, second Choice
	told         []Next // for new conversations
}

func (m *marshal) named(lead Choice) {
	if lead.ModelID != "" {
		lead.Permission = ""
		m.lead = lead
	}
}

// chosenOnThePage is a click in the other window, which tells it in the same way.
func (m *marshal) chosenOnThePage(lead, second Choice) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.named(lead)
	m.second = second
}

func (m *marshal) tells() []Next {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Next(nil), m.told...)
}

// withMarshal is a user with two engines, whose list takes a moment as that of real ones.
func withMarshal() (*world, Needs, *marshal) {
	w, needs, _, _ := two()
	m := &marshal{}
	needs.GetReady = func(_ context.Context, n Next) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if n.Conversation == "" {
			m.told = append(m.told, n)
			m.named(n.Lead)
			m.second = n.Second
		}
	}
	needs.Two.Next = func(context.Context) Choice {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.second
	}
	engines := needs.Engines
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		time.Sleep(100 * time.Millisecond)
		all, _, err := engines(ctx)
		m.mu.Lock()
		defer m.mu.Unlock()
		return all, m.lead, err
	}
	send := needs.Send
	needs.Send = func(ctx context.Context, said Message) <-chan Event {
		m.mu.Lock()
		m.named(Choice{EngineID: said.Engine, ModelID: said.Model, Effort: said.Effort})
		if said.Conversation == "" {
			m.second = Choice{}
		}
		m.mu.Unlock()
		return send(ctx, said)
	}
	return w, needs, m
}

// ofThePage is the adviser that is chosen there.
var ofThePage = Choice{EngineID: "two", ModelID: "swift"}

// over ends the last reply of a test, which the window would wait for when it closes.
func (s *seat) over(w *world) { s.t.Cleanup(func() { close(w.stream) }) }

func (s *seat) answers(w *world, conversation string) {
	s.t.Helper()
	s.ends(w, Event{Kind: TextPiece, Conversation: conversation, Text: "Yes."}, Event{Kind: Finished}, Event{Kind: Finished, Second: true})
}

// The adviser that was chosen on the page for the next conversation gets its first message, and
// not that of the one after it.
func (s *seat) advised(w *world) {
	s.t.Helper()
	s.sees("[ with the adviser ▾ ]")
	if m := s.say(w, "both"); m.Conversation != "" || m.Second != ofThePage {
		s.t.Fatalf("sent %+v", m)
	}
	s.answers(w, "c8")
	s.menu("New conversation")
	s.sees("A new conversation")
	time.Sleep(200 * time.Millisecond) // all lists have come
	if m := s.say(w, "alone"); m.Conversation != "" || m.Second.EngineID != "" {
		s.t.Fatalf("it was not chosen for this one: %+v", m)
	}
}

func TestTheAdviserOfThePageAfterAnOlderConversation(t *testing.T) {
	w, needs, m := withMarshal()
	s := sit(t, needs)
	s.over(w)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.answers(w, "c7")
	m.chosenOnThePage(Choice{}, ofThePage)
	s.menu("New conversation")
	s.sees("A new conversation")
	s.advised(w)
}

func TestTheAdviserOfThePageInAnEmptyConversation(t *testing.T) {
	w, needs, m := withMarshal()
	m.chosenOnThePage(Choice{}, ofThePage)
	s := sit(t, needs)
	s.over(w)
	s.sees("[ with the adviser ▾ ]")
	s.menu("New conversation")
	time.Sleep(200 * time.Millisecond)
	s.advised(w)
}

// Nobody waits for the list of the engines: a message that is sent before it has come has the
// adviser too.
func TestTheAdviserOfThePageBeforeTheEngines(t *testing.T) {
	w, needs, m := withMarshal()
	engines, slow := needs.Engines, make(chan struct{})
	close(slow)
	var mu sync.Mutex
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		mu.Lock()
		wait := slow
		mu.Unlock()
		<-wait
		return engines(ctx)
	}
	s := sit(t, needs)
	s.over(w)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.answers(w, "c7")
	m.chosenOnThePage(Choice{}, ofThePage)
	mu.Lock()
	slow = make(chan struct{})
	mu.Unlock()
	t.Cleanup(func() { close(slow) })
	s.menu("New conversation")
	s.sees("A new conversation")
	if m := s.say(w, "at once"); m.Second != ofThePage {
		t.Fatalf("sent %+v", m)
	}
}

// The lead that was chosen on the page is not lost to the one that was chosen here before.
func TestTheLeadOfThePage(t *testing.T) {
	w, needs, m := withMarshal()
	s := sit(t, needs)
	s.over(w)
	s.sees("Engine One Large")
	s.pick("Swift", "● Swift")
	s.say(w, "first")
	s.answers(w, "c7")
	m.chosenOnThePage(Choice{EngineID: "one", ModelID: "small"}, ofThePage)
	s.menu("New conversation")
	s.lastHas("Engine One Small")
	if m := s.say(w, "both"); m.Engine != "one" || m.Model != "small" || m.Second != ofThePage {
		t.Fatalf("sent %+v", m)
	}
}

// A lead that was chosen here and has got no message yet goes along to the new conversation,
// and the adviser of the page joins it.
func TestTheAdviserOfThePageJoinsTheLeadChosenHere(t *testing.T) {
	w, needs, m := withMarshal()
	s := sit(t, needs)
	s.over(w)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.answers(w, "c7")
	s.menu("Model and effort")
	s.tap("Small", "[ Close ]")
	s.lastHas("Engine One Small")
	m.chosenOnThePage(Choice{}, ofThePage)
	s.menu("New conversation")
	s.sees("A new conversation")
	s.sees("[ with the adviser ▾ ]")
	s.until("get both ready", func() bool {
		all := m.tells()
		return len(all) == 1 && all[0].Lead.ModelID == "small" && all[0].Second == ofThePage
	})
	if m := s.say(w, "both"); m.Model != "small" || m.Second != ofThePage {
		t.Fatalf("sent %+v", m)
	}
}

// What the user changes here is told, so the adviser that was taken away here does not come back.
func TestTheAdviserOfThePageIsTakenAwayHere(t *testing.T) {
	w, needs, m := withMarshal()
	s := sit(t, needs)
	s.over(w)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.answers(w, "c7")
	m.chosenOnThePage(Choice{}, ofThePage)
	s.menu("New conversation")
	s.sees("[ with the adviser ▾ ]")
	if all := m.tells(); len(all) != 0 {
		t.Fatalf("nothing was chosen here, and told %+v", all)
	}
	s.menu("Model and effort")
	s.tap("[ Remove ]", "[ Close ]")
	s.gone("[ with the adviser ▾ ]")
	s.until("tell it", func() bool {
		all := m.tells()
		return len(all) == 1 && all[0].Second.EngineID == ""
	})
	s.menu("New conversation")
	time.Sleep(200 * time.Millisecond)
	if m := s.say(w, "alone"); m.Second.EngineID != "" {
		t.Fatalf("sent %+v", m)
	}
}

// The model that was chosen here to lead does not advise itself.
func TestTheAdviserOfThePageIsTheLeadChosenHere(t *testing.T) {
	w, needs, m := withMarshal()
	s := sit(t, needs)
	s.over(w)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.answers(w, "c7")
	s.pick("Swift", "● Swift")
	m.chosenOnThePage(Choice{}, ofThePage)
	s.menu("New conversation")
	s.sees("A new conversation")
	time.Sleep(200 * time.Millisecond)
	if m := s.say(w, "alone"); m.Model != "swift" || m.Second.EngineID != "" {
		t.Fatalf("sent %+v", m)
	}
}
