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

// seat is an open session of the played engines.
type seat struct {
	EngineChoice
	mode string
	name string
	says chan Event // what it tells; the test closes nothing, Finished or Failed ends a reply
}

// duo plays engines of which any number of sessions are open at once.
type duo struct {
	mu      sync.Mutex
	opened  []*seat
	sent    []string // seat: whole text
	answers []string
	closed  int
	stuck   bool // no session goes into another mode
	modes   []Mode
	Needs
}

func (s *seat) place() string {
	if s.Advises {
		return "second " + s.Engine
	}
	return "lead " + s.Engine
}

func newDuo() *duo {
	d := &duo{modes: []Mode{{"ask", "Manual", "Always ask before making changes"}, {"plan", "Plan", ""}, {"auto", "Auto", ""}}}
	d.Needs = Needs{Store: memoryStore(), TitlesFor: func(e, _, m string) (string, string) { return strings.ToUpper(e), strings.ToUpper(m) },
		StartMode: func(string) (string, error) { return "auto", nil }}
	d.Engine = Engine{
		OpenTelling: func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
			d.mu.Lock()
			defer d.mu.Unlock()
			s := &seat{EngineChoice: c, mode: c.PermissionMode, says: make(chan Event), name: c.Resume}
			if s.name == "" { // not a number: two that open side by side come in any order
				s.name = "key of " + s.place()
			}
			if s.mode == "" {
				s.mode = "ask"
			}
			d.opened = append(d.opened, s)
			return s, nil
		},
		SetMode: func(_ context.Context, s Session, mode string) error {
			d.mu.Lock()
			defer d.mu.Unlock()
			if !d.stuck {
				s.(*seat).mode = mode
			}
			return nil
		},
		Modes: func(s Session) Modes {
			d.mu.Lock()
			defer d.mu.Unlock()
			return Modes{List: d.modes, Now: s.(*seat).mode}
		},
		Reads: func(string) Reading { return Reading{Holds: true} }, // its modes are known when it is open
		Send: func(ctx context.Context, s Session, m EngineMessage) <-chan Event {
			one := s.(*seat)
			d.mu.Lock()
			d.sent = append(d.sent, one.place()+" in "+one.mode+": "+m.Text)
			d.mu.Unlock()
			out := make(chan Event)
			go func() {
				defer close(out)
				for {
					select {
					case ev := <-one.says:
						out <- ev
						if ev.Kind == Finished || ev.Kind == Failed {
							return
						}
					case <-ctx.Done():
						return
					}
				}
			}()
			return out
		},
		Answer: func(s Session, q, c string) error {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.answers = append(d.answers, s.(*seat).place()+" "+q+"="+c)
			return nil
		},
		Cancel:  func(s Session) error { s.(*seat).says <- Event{Kind: Failed, Text: "cancelled"}; return nil },
		Key:     func(s Session) string { return s.(*seat).name },
		Resumed: func(s Session) bool { return s.(*seat).Resume != "" },
		Close:   func(Session) { d.mu.Lock(); d.closed++; d.mu.Unlock() },
	}
	return d
}

// got waits for the message number n and returns it with the session that has it.
func (d *duo) got(t *testing.T, place string, n int) (string, *seat) {
	t.Helper()
	text := ""
	eventually(t, fmt.Sprintf("%s has message %d", place, n), func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		k := 0
		for _, s := range d.sent {
			if strings.HasPrefix(s, place+" ") {
				if k++; k == n {
					text = s
					return true
				}
			}
		}
		return false
	})
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range slices.Backward(d.opened) {
		if s.place() == place {
			return text, s
		}
	}
	return "", nil
}

func (s *seat) reply(text string) {
	s.says <- Event{Kind: TextPiece, Text: text}
	s.says <- Event{Kind: Finished}
}

// swap lets the two change places, as a window does it: it names no account and no mode.
func swap(t *testing.T, h *Head, id string) {
	t.Helper()
	c, err := h.Open(id)
	must(t, err)
	now := c.GoesOn
	must(t, h.SetVoices(id, Voice{Engine: now.Second.Engine, Model: now.Second.Model}, &Voice{Engine: now.Engine, Model: now.Model}))
}

// alone lets only one of the two go on.
func alone(t *testing.T, h *Head, id string, keep Seat) {
	t.Helper()
	c, err := h.Open(id)
	must(t, err)
	lead := Voice{Engine: c.GoesOn.Engine, Model: c.GoesOn.Model}
	if keep == SeatSecond {
		lead = Voice{Engine: c.GoesOn.Second.Engine, Model: c.GoesOn.Second.Model}
	}
	must(t, h.SetVoices(id, lead, nil))
}

func only(all []Event, who Seat) string {
	var kinds []string
	for _, e := range all {
		if e.Voice == who {
			kinds = append(kinds, string(e.Kind))
		}
	}
	return strings.Join(kinds, " ")
}

func contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Fatalf("%q is missing in:\n%s", p, text)
		}
	}
}

// Both answer side by side in one stream, the second in its reading mode and without
// questions; each hears the other with the next message; it stays over a restart and a swap.
func TestTwoModelsAnswerInOneConversation(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	events := h.Take(context.Background(), Message{Text: "How?", Engine: "a", Model: "a1", PermissionMode: "ask", Second: &Voice{Engine: "b", Model: "b1"}})
	id := until(t, events, VoiceStarted)[0].Conversation
	other, follows := h.Follow(context.Background(), id)
	if !follows {
		t.Fatal("no second window can follow")
	}
	var seen []Event
	done := make(chan bool)
	go func() {
		for ev := range events {
			seen = append(seen, ev)
		}
		close(done)
	}()
	text, lead := d.got(t, "lead a", 1)
	contains(t, text, "in ask", "You are the Marshal")
	text, second := d.got(t, "second b", 1)
	contains(t, text, "in plan", "You only advise", "A (A1)", "The user's message:\n\nHow?")
	if strings.Contains(text, "You are the Marshal") {
		t.Fatal("the second was told that it is the Marshal")
	}

	lead.says <- Event{Kind: TextPiece, Text: "I "}
	second.says <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Change it?", Plan: "1. Look", Choices: []Choice{{ID: "y"}, {ID: "n", No: true}}}}
	second.reply("Better not.")
	running, err := h.Open(id)
	must(t, err)
	eventually(t, "the second's reply is saved while the lead goes on", func() bool {
		r, _, _ := d.Store.Load("turn", id+"."+running.Turns[0].ID)
		return strings.Contains(string(r.Data), "Better not.")
	})
	if c, _ := h.Open(id); c.Turns[0].State != TurnRunning || c.Turns[0].SecondReply.State != TurnRunning || c.Turns[0].SecondReply.Reply != nil {
		t.Fatalf("while one runs: %+v", c.Turns[0])
	}
	lead.reply("did it.")
	<-done
	all := rest(t, other)
	if got := only(all, SeatSecond); got != "voice-started progress progress progress text text voice-ended" {
		t.Fatalf("the second told: %s", got)
	}
	if got := only(all, SeatLead); got != "voice-started progress progress progress text text voice-ended" {
		t.Fatalf("the lead told: %s", got)
	}
	if got := only(all, ""); got != "progress finished" || all[len(all)-1].Kind != Finished || seen[len(seen)-1].Kind != Finished {
		t.Fatalf("the whole turn told: %s", got)
	}
	eventually(t, "the second was told no", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return slices.Equal(d.answers, []string{"second b q=n"})
	})
	turn := last(t, h, id)
	if turn.Reply[0].Text != "I did it." || turn.SecondReply.State != TurnFinished ||
		turn.SecondReply.Facts.Model != "B1" || len(turn.SecondReply.Reply) != 1 || turn.PermissionMode != "ask" {
		t.Fatalf("saved: %+v %+v", turn, turn.SecondReply)
	}
	if found, _ := h.Find(context.Background(), "better not"); len(found) != 1 {
		t.Fatal("the second's reply is not found")
	}

	// Only the lead, then only the second, then both again: each hears what it missed.
	events = h.Take(context.Background(), Message{Conversation: id, Text: "L", Who: SeatLead})
	text, _ = d.got(t, "lead a", 2)
	contains(t, text, "B (B1) said:", "Better not.", "advice and no order")
	lead.reply("Lead alone.")
	if got := only(rest(t, events), SeatSecond); got != "" {
		t.Fatalf("the second was asked: %s", got)
	}
	events = h.Take(context.Background(), Message{Conversation: id, Text: "S", Who: SeatSecond})
	text, _ = d.got(t, "second b", 2)
	contains(t, text, "I did it.", "The user said:\nL", "Lead alone.", "only advise")
	second.reply("Second alone.")
	all = rest(t, events)
	if turn = last(t, h, id); turn.Engine != "a" || turn.Reply != nil || turn.State != TurnFinished || turn.EngineSession != "key of lead a" || all[len(all)-1].Facts.Engine != "B" {
		t.Fatalf("only the second: %+v, %+v", turn, all[len(all)-1])
	}

	// After a restart both go on in their own sessions.
	h.Close()
	h = connected(d.Needs)
	events = h.Take(context.Background(), Message{Conversation: id, Text: "Both"})
	text, lead = d.got(t, "lead a", 3)
	contains(t, text, "The user said:\nS", "Second alone.")
	if strings.Contains(text, "Better not.") || lead.Resume != "key of lead a" {
		t.Fatalf("the lead goes on in %q with:\n%s", lead.Resume, text)
	}
	_, second = d.got(t, "second b", 3)
	if second.Resume != "key of second b" || second.mode != "plan" {
		t.Fatalf("the second goes on in %+v", second)
	}
	lead.reply("1")
	second.reply("Do it so.")
	rest(t, events)

	// They change places, over a restart too; what waits follows.
	free(t, h, id) // or the news begin with the turn that ends
	news := h.Watch(context.Background())
	swap(t, h, id)
	if n := <-news; n.Kind != NewsVoices || n.Conversation != id {
		t.Fatalf("news: %+v", n)
	}
	h.Close()
	h = connected(d.Needs)
	if c, _ := h.Open(id); c.GoesOn.Engine != "b" || c.GoesOn.Second.Engine != "a" || c.GoesOn.Second.PermissionMode != "ask" {
		t.Fatalf("after the swap: %+v", c.GoesOn)
	}
	events = h.Take(context.Background(), Message{Conversation: id, Text: "Now you"})
	text, lead = d.got(t, "lead b", 1)
	contains(t, text, "in auto", "You are the Marshal", "I did it.", "Better not.")
	text, second = d.got(t, "second a", 1)
	contains(t, text, "in plan", "You only advise", "B (B1)")
	if lead.Resume != "" || second.Resume != "" {
		t.Fatal("a role was taken into the other place")
	}
	lead.reply("x")
	second.reply("y")
	rest(t, events)

	copied, err := h.Copy(id, "")
	must(t, err)
	if c, _ := h.Open(copied.ID); c.GoesOn.Second == nil || c.Turns[0].SecondReply.EngineSession != "" {
		t.Fatalf("the copy: %+v", c.GoesOn)
	}
	alone(t, h, copied.ID, SeatLead)
	swap(t, h, id) // and back: the mode from before is there again
	if c, _ := h.Open(id); c.GoesOn.Engine != "a" || c.GoesOn.PermissionMode != "ask" {
		t.Fatalf("back: %+v", c.GoesOn)
	}
	if c, _ := h.Open(copied.ID); c.GoesOn.Engine != "b" || c.GoesOn.Second != nil {
		t.Fatalf("the copy without its second: %+v", c.GoesOn)
	}
	h.Close()
	if d.closed != len(d.opened) {
		t.Fatalf("%d sessions opened, %d closed", len(d.opened), d.closed)
	}
}

// One stops, fails or reaches its limit, and the other goes on; then one goes on alone.
func TestOneOfTwoFallsSilent(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	id := ""
	var started Event
	ask := func(text string) <-chan Event {
		m := Message{Conversation: id, Text: text}
		if id == "" {
			m.Engine, m.Model, m.Second = "a", "a1", &Voice{Engine: "a", Model: "a2"}
		}
		events := h.Take(context.Background(), m)
		started = until(t, events, VoiceStarted)[0]
		id = started.Conversation
		return events
	}
	events := ask("one")
	_, lead := d.got(t, "lead a", 1)
	_, second := d.got(t, "second a", 1)
	lead.says <- Event{Kind: Failed, Text: "The limit is reached.", Limit: &Limit{Until: time.Now().Add(time.Hour)}}
	all := until(t, events, VoiceEnded)
	end := all[len(all)-1]
	if end.Voice != SeatLead || end.Text != "The limit is reached." || !end.Limited {
		t.Fatalf("%+v", end)
	}
	second.reply("Still here.")
	if all = rest(t, events); all[len(all)-1].Kind != Failed || slices.ContainsFunc(all, func(e Event) bool { return e.Kind == Asked }) {
		t.Fatalf("%+v", all)
	}
	if turn := last(t, h, id); turn.State != TurnFailed || turn.SecondReply.State != TurnFinished {
		t.Fatalf("%+v", turn)
	}

	// Each has its own Stop, and that of the last one is Stop.
	events = ask("two")
	_, _ = d.got(t, "lead a", 2)
	_, _ = d.got(t, "second a", 2)
	if !h.StopOneTurn(id, started.Turn, SeatLead) {
		t.Fatal("lead did not stop")
	}
	all = until(t, events, VoiceEnded)
	if end = all[len(all)-1]; end.Voice != SeatLead || !end.Stopped || end.EndedByMarshal {
		t.Fatalf("%+v", end)
	}
	second.reply("Goes on.")
	if all = rest(t, events); !all[len(all)-1].Stopped {
		t.Fatalf("%+v", all)
	}
	if turn := last(t, h, id); turn.State != TurnStopped || turn.EndedByMarshal || turn.SecondReply.State != TurnFinished {
		t.Fatalf("%+v", turn)
	}
	events = ask("three")
	_, _ = d.got(t, "lead a", 3)
	_, _ = d.got(t, "second a", 3)
	h.StopTurn(id, started.Turn)
	rest(t, events)
	if turn := last(t, h, id); turn.State != TurnStopped || turn.SecondReply.State != TurnStopped || turn.SecondReply.EndedByMarshal {
		t.Fatalf("%+v %+v", turn, turn.SecondReply)
	}

	// The second goes on alone, as the Marshal, and its other session is closed. What
	// waited for the old lead goes to it.
	events = ask("four")
	_, _ = d.got(t, "lead a", 4)
	_, err := h.Queue(Message{Conversation: id, Text: "five", Engine: "a", Model: "a1", Who: SeatSecond})
	must(t, err)
	alone(t, h, id, SeatSecond)
	_, _ = d.got(t, "second a", 4)
	lead.reply("1")
	second.reply("2")
	rest(t, events)
	text, lead := d.got(t, "lead a", 5)
	if lead.Model != "a2" || lead.Resume == "" {
		t.Fatalf("goes on in %+v", lead)
	}
	contains(t, text, "in auto", "A (A2) said:\n2")
	if h.seconds.Has(id) {
		t.Fatal("the second's session is still open")
	}
	lead.reply("alone")
	eventually(t, "it is over", func() bool { return last(t, h, id).State == TurnFinished })
	if turn := last(t, h, id); turn.Second != nil || turn.Who != "" || turn.SecondReply != nil {
		t.Fatalf("%+v", turn)
	}
	if h.SetVoices(id, Voice{Engine: "a", Model: "a2"}, &Voice{Engine: "a", Model: "a2"}) != errSameModel {
		t.Fatal("what makes no sense was done")
	}
	h.Close()
}

// An engine that cannot be held to reading gets no message, and one that leaves its mode or
// cannot be told no is stopped.
func TestTheSecondOnlyAdvises(t *testing.T) {
	for _, c := range []struct {
		what, failure string
		prepare       func(*duo)
		says          *Event
	}{
		{"no such mode", "names no permission mode", func(d *duo) { d.modes = d.modes[:1] }, nil},
		{"the mode does not change", "did not go into", func(d *duo) { d.stuck = true }, nil},
		{"not connected", errNoTwo.Error(), func(d *duo) { d.Engine.Modes = nil }, nil},
		{"it leaves the mode", "left the permission mode", nil, &Event{Kind: ModeChanged, PermissionMode: "auto"}},
		{"no is not taken", "could not be told no", func(d *duo) { d.Engine.Answer = func(Session, string, string) error { return errors.New("no") } },
			&Event{Kind: Asked, Question: Question{ID: "q", Choices: []Choice{{ID: "n", No: true}}}}},
		{"there is no no", "could not be told no", nil, &Event{Kind: Asked, Question: Question{ID: "q", Choices: []Choice{{ID: "y"}}}}},
	} {
		d := newDuo()
		if c.prepare != nil {
			c.prepare(d)
		}
		h := connected(d.Needs)
		events := h.Take(context.Background(), Message{Text: "Go", Engine: "a", Second: &Voice{Engine: "b"}})
		_, lead := d.got(t, "lead a", 1)
		if c.says != nil {
			_, second := d.got(t, "second b", 1)
			second.says <- *c.says
		}
		all := until(t, events, VoiceEnded)
		if end := all[len(all)-1]; end.Voice != SeatSecond || !strings.Contains(end.Text, c.failure) {
			t.Errorf("%s: %+v", c.what, end)
		}
		lead.reply("fine")
		if all = rest(t, events); all[len(all)-1].Kind != Finished {
			t.Errorf("%s: the lead did not go on: %+v", c.what, all)
		}
		if c.says == nil && len(d.sent) != 1 {
			t.Errorf("%s: the second got the message", c.what)
		}
		if h.seconds.Has(all[0].Conversation) {
			t.Errorf("%s: its session is kept", c.what)
		}
		h.Close()
	}
}

// Two models of one engine: who leads changes, and what the user allowed does not.
func TestModeStaysWhenTheSameEngineLeads(t *testing.T) {
	d := newDuo() // new conversations begin in auto
	h := connected(d.Needs)
	id := ""
	n := 0
	leads := func(m Message, model, mode string) {
		t.Helper()
		m.Conversation, m.Text, m.Who = id, "Go", SeatLead
		events := h.Take(context.Background(), m)
		n++
		text, lead := d.got(t, "lead a", n)
		if contains(t, text, "in "+mode+": "); lead.Model != model {
			t.Fatalf("%s leads and not %s", lead.Model, model)
		}
		lead.reply("ok")
		id = rest(t, events)[0].Conversation
	}
	leads(Message{Engine: "a", Model: "a1", PermissionMode: "ask", Second: &Voice{Engine: "a", Model: "a2"}}, "a1", "ask")
	swap(t, h, id)
	leads(Message{}, "a2", "ask")
	leads(Message{PermissionMode: "plan"}, "a2", "plan")
	swap(t, h, id)
	leads(Message{}, "a1", "plan") // not in the one it had before
	leads(Message{PermissionMode: "ask"}, "a1", "ask")
	alone(t, h, id, SeatSecond)
	leads(Message{}, "a2", "ask")
	h.Close()
}

func TestStopOneTurn(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(context.Background(), Message{
		Text: "one", Engine: "a", Model: "a1", Second: &Voice{Engine: "a", Model: "a2"},
	})
	first := until(t, events, VoiceStarted)[0]
	id := first.Conversation
	_, lead := d.got(t, "lead a", 1)
	_, second := d.got(t, "second a", 1)
	lead.reply("First lead.")
	second.reply("First adviser.")
	rest(t, events)

	events = h.Take(context.Background(), Message{Conversation: id, Text: "two"})
	turn := until(t, events, VoiceStarted)[0].Turn
	d.got(t, "lead a", 2)
	d.got(t, "second a", 2)
	_, err := h.Queue(Message{Conversation: id, Text: "three"})
	must(t, err)
	if h.StopOneTurn(id, first.Turn, SeatLead) || h.StopOneTurn(id, "", SeatSecond) {
		t.Fatal("accepted a Stop from another turn")
	}
	if !h.StopOneTurn(id, turn, SeatSecond) {
		t.Fatal("could not stop the adviser")
	}
	all := until(t, events, VoiceEnded)
	if end := all[len(all)-1]; end.Voice != SeatSecond || !end.Stopped || end.EndedByMarshal {
		t.Fatalf("unexpected voice ending: %+v", end)
	}
	if h.StopOneTurn(id, turn, SeatSecond) || texts(t, h, id) != "three" {
		t.Fatal("stopping the adviser affected the lead or held the queue")
	}
	if !h.StopOneTurn(id, turn, SeatLead) {
		t.Fatal("could not stop the remaining lead")
	}
	all = rest(t, events)
	if !all[len(all)-1].Stopped || texts(t, h, id) != "three*" || h.StopOneTurn(id, turn, SeatLead) {
		t.Fatal("the last Stop must end the turn and hold the queue")
	}
}
