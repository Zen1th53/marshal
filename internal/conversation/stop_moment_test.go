package conversation

import (
	"context"
	"testing"
)

// heardLate is a context whose end reaches those made from it only when the test lets it, as
// it can be for a moment on a busy computer.
type heardLate struct {
	context.Context
	goesOn chan struct{}
}

// Value hides that a cancellable context is inside, so that AfterFunc is asked.
func (heardLate) Value(any) any { return nil }

func (c heardLate) AfterFunc(f func()) func() bool {
	return context.AfterFunc(c.Context, func() { <-c.goesOn; f() })
}

// takes is Take for a new conversation, with a Stop that is heard late.
func takes(t *testing.T, h *Head, m Message) (events <-chan Event, live *running, late heardLate) {
	t.Helper()
	inner, end := context.WithCancel(context.Background())
	late = heardLate{inner, make(chan struct{})}
	m.Conversation = newID()
	live = newRunning(newID(), m.Conversation, end)
	if refusal := h.begin(m.Conversation, live); refusal != "" {
		t.Fatal(refusal)
	}
	go h.run(late, live, m, true)
	out := make(chan Event)
	go live.deliver(context.Background(), out)
	return out, live, late
}

// The Stop of the whole turn is also that of the adviser, however late the adviser's own part
// of the turn hears it.
func TestTheStopOfTheTurnStopsTheAdviser(t *testing.T) {
	outcome := func(string, string) Outcome { return Outcome{Look: true, Changes: "price.go\n+ cents"} }
	for _, c := range []struct {
		name     string
		outcome  func(string, string) Outcome
		until    func(*duo) // what is said before the Stop
		stop     func(*Head, *running)
		after    func(*duo) // what is said between the Stop and the moment it is heard
		lead     TurnState
		byItself bool // Marshal ended it, not the user
	}{
		{
			name:  "while the lead works",
			until: func(d *duo) { d.speaks(t, "second b", 1, useCents); d.got(t, "lead a", 1) },
			lead:  TurnStopped,
		}, {
			name:  "by the Stop of the lead",
			until: func(d *duo) { d.speaks(t, "second b", 1, useCents); d.got(t, "lead a", 1) },
			stop:  func(h *Head, live *running) { h.StopOneTurn(live.conversation, live.turn, SeatLead) },
			lead:  TurnStopped,
		}, {
			name:     "when the window that sent it is closed",
			until:    func(d *duo) { d.speaks(t, "second b", 1, useCents); d.got(t, "lead a", 1) },
			stop:     func(_ *Head, live *running) { live.stop() },
			lead:     TurnStopped,
			byItself: true,
		}, {
			name: "after the adviser could not be reached",
			until: func(d *duo) {
				_, second := d.got(t, "second b", 1)
				second.says <- Event{Kind: Failed, Text: "Nobody is signed in."}
				d.got(t, "lead a", 1)
			},
			lead: TurnStopped,
		}, {
			name:  "while the adviser ends its guidance",
			until: func(d *duo) { d.got(t, "second b", 1) },
			after: func(d *duo) { d.speaks(t, "second b", 1, useCents) },
			lead:  TurnStopped,
		}, {
			name:    "while the adviser ends its look",
			outcome: outcome,
			until: func(d *duo) {
				d.speaks(t, "second b", 1, useCents)
				d.speaks(t, "lead a", 1, "Done.")
				d.got(t, "second b", 2)
			},
			after: func(d *duo) { d.speaks(t, "second b", 2, "Fine.\nVERDICT: AGREE") },
			lead:  TurnFinished,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDuo()
			d.Outcome = c.outcome
			h := connected(d.Needs)
			events, live, late := takes(t, h, Message{Text: "Go", Engine: "a", Second: &Voice{Engine: "b"}})
			c.until(d)
			if c.stop == nil {
				c.stop = func(h *Head, live *running) { h.StopTurn(live.conversation, live.turn) }
			}
			c.stop(h, live)
			if c.after != nil {
				c.after(d)
			}
			all := rest(t, events)
			close(late.goesOn)
			h.Close()

			if end := endOf(all, SeatSecond); !end.Stopped || end.EndedByMarshal != c.byItself || end.Text != "" {
				t.Errorf("the adviser's end is told as %+v", end)
			}
			turn := last(t, h, live.conversation)
			r := turn.SecondReply
			if turn.State != c.lead || turn.CutOff != c.byItself || turn.EndedByMarshal != c.byItself {
				t.Errorf("the turn is saved as %s, cut off %v, by Marshal %v", turn.State, turn.CutOff, turn.EndedByMarshal)
			}
			if r.State != TurnStopped || r.CutOff != c.byItself || r.EndedByMarshal != c.byItself || r.Failure != "" {
				t.Errorf("the adviser is saved as %s, cut off %v, by Marshal %v, failure %q", r.State, r.CutOff, r.EndedByMarshal, r.Failure)
			}
		})
	}
}

// What nobody stopped has finished, and the Stop of the adviser alone is not that of the turn.
func TestOnlyAStopStopsTheAdviser(t *testing.T) {
	for _, stops := range []bool{false, true} {
		d := newDuo()
		h := connected(d.Needs)
		events, live, late := takes(t, h, Message{Text: "Go", Engine: "a", Second: &Voice{Engine: "b"}})
		d.speaks(t, "second b", 1, useCents)
		_, lead := d.got(t, "lead a", 1)
		want := TurnFinished
		if stops {
			want = TurnStopped
			if !h.StopOneTurn(live.conversation, live.turn, SeatSecond) {
				t.Fatal("the adviser did not stop")
			}
		}
		lead.reply("Done.")
		all := rest(t, events)
		close(late.goesOn)
		h.Close()
		turn := last(t, h, live.conversation)
		if turn.State != TurnFinished || turn.SecondReply.State != want || turn.SecondReply.EndedByMarshal || endOf(all, SeatSecond).Stopped != stops {
			t.Errorf("stopped %v: %+v %+v", stops, turn, turn.SecondReply)
		}
	}
}
