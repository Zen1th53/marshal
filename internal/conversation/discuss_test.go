package conversation

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// speaks waits until a model has its message number n and lets it reply.
func (d *duo) speaks(t *testing.T, place string, n int, text string) (told string) {
	t.Helper()
	told, s := d.got(t, place, n)
	s.reply(text)
	return told
}

const (
	nothingToAdd = "VERDICT: NOTHING TO ADD"
	useCents     = "Use cents, see price.go.\nVERDICT: GUIDANCE"
)

// taught are the needs with which a session is told all that it can be told.
func (d *duo) taught() *Head {
	d.KnownFor = func(string, string) string { return "Prices are kept." }
	d.Work = func() string { return "One build runs." }
	d.TreeProtocol = func() string { return "Import only children." }
	return connected(d.Needs)
}

func TestTheLeadHearsTheGuidanceBeforeItBegins(t *testing.T) {
	d := newDuo()
	h := d.taught()
	defer h.Close()
	events := h.Take(context.Background(), Message{Text: "Add a price", Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}})
	text := d.speaks(t, "second b", 1, useCents)
	contains(t, text, "in plan", "You are the adviser", "Speak to A (A1), not to the user", "Before A (A1) begins", "VERDICT: GUIDANCE")
	if !strings.HasSuffix(text, "The user's message:\n\nAdd a price") {
		t.Fatalf("the user's message does not stand last:\n%s", text)
	}
	text = d.speaks(t, "lead a", 1, "It costs 5 cents.")
	contains(t, text, "You are the Marshal", "Prices are kept.", "Your adviser, B (B1)", "--- advice ---\nUse cents, see price.go.\n--- end of the advice ---")
	if strings.Contains(text, "VERDICT") || !strings.HasSuffix(text, "The user's message:\n\nAdd a price") {
		t.Fatalf("the lead was told:\n%s", text)
	}
	rest(t, events)
}

// Without advice the lead gets just what it gets as the only model.
func TestWithoutAdviceTheLeadIsToldTheUsualBytes(t *testing.T) {
	one := newDuo()
	h := one.taught()
	var usual []string
	id := ""
	for n, m := range []Message{{Text: "Add a price", Engine: "a", Model: "a1", Files: []File{{Path: "/x"}}}, {Text: "And now?"}} {
		m.Conversation = id
		events := h.Take(context.Background(), m)
		usual = append(usual, one.speaks(t, "lead a", n+1, "Yes."))
		id = rest(t, events)[0].Conversation
	}
	h.Close()

	for name, says := range map[string]Event{
		"nothing to add": {Kind: TextPiece, Text: nothingToAdd},
		"not reached":    {Kind: Failed, Text: "Nobody is signed in."},
	} {
		d := newDuo()
		h := d.taught()
		id := ""
		for n, m := range []Message{{Text: "Add a price", Engine: "a", Model: "a1", Files: []File{{Path: "/x"}}, Second: &Voice{Engine: "b"}}, {Text: "And now?"}} {
			m.Conversation = id
			events := h.Take(context.Background(), m)
			eventually(t, "the second is asked", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return len(d.sent) == 2*n+1 })
			d.mu.Lock()
			second := d.opened[len(d.opened)-1]
			for _, s := range d.opened {
				if s.Advises {
					second = s
				}
			}
			d.mu.Unlock()
			if second.says <- says; says.Kind != Failed {
				second.says <- Event{Kind: Finished}
			}
			if told := d.speaks(t, "lead a", n+1, "Yes."); told != usual[n] {
				t.Errorf("%s: message %d of the lead is\n%s\nand not\n%s", name, n+1, told, usual[n])
			}
			id = rest(t, events)[0].Conversation
		}
		h.Close()
	}
}

func exchanges(parts []Part) string {
	var all []string
	for _, p := range parts {
		if e := p.Exchange; e != nil {
			all = append(all, fmt.Sprintf("%d %s %s to=%s", e.Number, e.Kind, e.Result, e.To))
		}
	}
	return strings.Join(all, ", ")
}

// Both begin and end once, however often they speak, and what a window hears of the rounds is
// what is saved.
func TestADiscussionIsToldAndSavedAlike(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(context.Background(), Message{Text: "What does it cost?", Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}})
	d.speaks(t, "second b", 1, useCents)
	d.speaks(t, "lead a", 1, "5 cents.")
	all := rest(t, events)
	if got := only(all, SeatSecond); got != "voice-started exchanged progress progress progress text exchanged voice-ended" {
		t.Errorf("the adviser told: %s", got)
	}
	if got := only(all, SeatLead); got != "voice-started progress exchanged progress progress progress text exchanged voice-ended" {
		t.Errorf("the lead told: %s", got)
	}
	if last := all[len(all)-1]; last.Kind != Finished || last.Voice != "" {
		t.Errorf("the last: %+v", last)
	}
	for _, ev := range all {
		if ev.Kind == TextPiece && strings.Contains(ev.Text, "VERDICT") {
			t.Errorf("shown: %q", ev.Text)
		}
		if ev.Kind == Progress && ev.Text == adviserLine && ev.Voice != SeatLead {
			t.Errorf("%+v", ev)
		}
	}
	turn := last(t, h, all[0].Conversation)
	if got := exchanges(turn.SecondReply.Reply); got != "1 guidance guidance-given to=lead" || turn.SecondReply.Reply[1].Text != "Use cents, see price.go." || turn.SecondReply.State != TurnFinished {
		t.Errorf("the adviser's: %s %+v", got, turn.SecondReply)
	}
	if got := exchanges(turn.Reply); got != "2 to-adviser went-on to=" || turn.Reply[1].Text != "5 cents." || turn.State != TurnFinished {
		t.Errorf("the lead's: %s %+v", got, turn)
	}
}

// Each hears with the next message what it did not hear in the discussion, and nothing twice.
func TestWhatWasSaidInADiscussionIsNotToldAgain(t *testing.T) {
	for _, restart := range []bool{false, true} {
		d := newDuo()
		h := connected(d.Needs)
		events := h.Take(context.Background(), Message{Text: "What does it cost?", Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}})
		d.speaks(t, "second b", 1, useCents)
		d.speaks(t, "lead a", 1, "5 cents.")
		id := rest(t, events)[0].Conversation
		if restart {
			h.Close()
			h = connected(d.Needs)
		}
		events = h.Take(context.Background(), Message{Conversation: id, Text: "Really?"})
		text := d.speaks(t, "second b", 2, nothingToAdd)
		contains(t, text, "A (A1) said:\n5 cents.", "you speak to A (A1), which leads", "Before A (A1) begins")
		if strings.Contains(text, "Use cents") || strings.Contains(text, "What does it cost?") {
			t.Errorf("restart %v, the adviser is told again:\n%s", restart, text)
		}
		if text = d.speaks(t, "lead a", 2, "Yes."); strings.Contains(text, "Use cents") || strings.Contains(text, "advice") {
			t.Errorf("restart %v, the lead is told again:\n%s", restart, text)
		}
		rest(t, events)
		h.Close()
	}
}

// An adviser that fell out does not leave the user without a reply, and its column says why.
func TestTheLeadGoesOnWithoutAnAdviser(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}})
	_, second := d.got(t, "second b", 1)
	second.says <- Event{Kind: Failed, Text: "The limit is reached.", Limit: &Limit{Until: time.Now().Add(time.Hour)}}
	d.speaks(t, "lead a", 1, "Yes.")
	all := rest(t, events)
	id := all[0].Conversation
	if turn := last(t, h, id); all[len(all)-1].Kind != Finished || turn.State != TurnFinished || turn.SecondReply.State != TurnFailed || !turn.SecondReply.Limited ||
		exchanges(turn.SecondReply.Reply) != "1 guidance not-reached to=" || turn.SecondReply.Reply[0].Exchange.Why != "The limit is reached." {
		t.Fatalf("%+v %+v", turn, turn.SecondReply)
	}

	// Until its limit is free it is not asked, and that is said.
	events = h.Take(context.Background(), Message{Conversation: id, Text: "two"})
	text := d.speaks(t, "lead a", 2, "Yes.")
	rest(t, events)
	if e := last(t, h, id).SecondReply.Reply[0].Exchange; e.Result != ExchangeNotReached || !strings.Contains(e.Why, "limit") || len(d.sent) != 3 || strings.Contains(text, "limit") {
		t.Fatalf("%+v, sent %q", e, d.sent)
	}
}

// The time for a round ends only the adviser's part.
func TestGuidanceThatTakesTooLong(t *testing.T) {
	for says, want := range map[string]string{"Use cents. And then": "Use cents.", "And then": ""} {
		d := newDuo()
		h := New()
		h.within.guidance = 50 * time.Millisecond
		d.ReplayFor = allowHistory
		h.Connect(d.Needs)
		events := h.Take(context.Background(), Message{Text: "one", Engine: "a", Second: &Voice{Engine: "b"}})
		_, second := d.got(t, "second b", 1)
		second.says <- Event{Kind: TextPiece, Text: says}
		text := d.speaks(t, "lead a", 1, "Yes.")
		if want != "" {
			contains(t, text, "(cut short)", "Use cents.\n--- end")
		} else if strings.Contains(text, "advice") {
			t.Error(text)
		}
		turn := last(t, h, rest(t, events)[0].Conversation)
		e := turn.SecondReply.Reply[0].Exchange
		if !e.CutShort || (want == "") != (e.Result == ExchangeNotReached) || turn.SecondReply.EndedByMarshal || turn.SecondReply.CutOff || turn.State != TurnFinished {
			t.Errorf("%q: %+v %+v", says, e, turn.SecondReply)
		}
		h.Close()
	}
}
