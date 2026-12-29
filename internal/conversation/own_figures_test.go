package conversation

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// answers lets a model reply and name what it really is and what it used.
func (s *seat) answers(text, model string, out int) {
	s.says <- Event{Kind: TextPiece, Text: text}
	s.says <- Event{Kind: Finished, Facts: Facts{Engine: strings.ToUpper(s.Engine), Model: model, TokensOut: out}}
}

// Each of the two has the time of its own rounds. The other one's and the user's are not in it.
func TestEachOfTheTwoHasItsOwnTime(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	p := d.plays(t, h, vouchers)
	const slow = 300 * time.Millisecond
	p.says("b: " + holdsTo + against)
	_, s := p.next("a")
	time.Sleep(slow)
	s.changes("price/price_test.go")
	s.reply(leftOut)
	p.says("b: " + standsBy + notDone)
	until(t, p.events, Asked)
	time.Sleep(slow)
	turn := func() Turn { return last(t, h, p.id) }
	must(t, h.Answer(p.id, p.turn+".order", "aside"))
	all := rest(t, p.events)
	lead, second := turn().Facts, turn().SecondReply.Facts
	if lead.Worked < slow || lead.Worked > lead.Duration-slow || second.Worked <= 0 || second.Worked > second.Duration-2*slow {
		t.Errorf("the lead %+v\nthe adviser %+v", lead, second)
	}
	for seat, want := range map[Seat]time.Duration{SeatLead: lead.Worked, SeatSecond: second.Worked} {
		if end := endOf(all, seat); end.Facts.Worked != want {
			t.Errorf("%s was told %v, saved %v", seat, end.Facts.Worked, want)
		}
	}
}

// With one model, what the user waited is all there is.
func TestOneModelHasNoTimeOfItsOwn(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(t.Context(), Message{Text: "one", Engine: "a"})
	d.speaks(t, "lead a", 1, "Yes.")
	turn := last(t, h, rest(t, events)[0].Conversation)
	if text, _ := json.Marshal(turn.Facts); turn.Facts.Worked != 0 || strings.Contains(string(text), "worked") {
		t.Errorf("%s", text)
	}
}

// An engine can answer with another model than the chosen one while it only reads and plans. From
// its first round on that is the one that is named, to the windows and to the lead.
func TestTheAdviserIsNamedAsWhatItIs(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer func() { h.Close() }()
	p := d.plays(t, h, "Add a price")
	_, s := p.next("b")
	s.answers(useCents, "Sonnet", 30)
	over := until(t, p.events, Exchanged) // it begins
	over = append(over, until(t, p.events, Exchanged)...)
	for over[len(over)-1].Voice != SeatSecond || over[len(over)-1].Exchange.Result == "" {
		over = until(t, p.events, Exchanged)
	}
	if f := over[len(over)-1].Facts; f.Engine != "B" || f.Model != "Sonnet" {
		t.Errorf("the windows are told %+v", f)
	}
	contains(t, p.says(doubts), "Your adviser, B (Sonnet)")
	p.says(objects, doubts, objects)
	q := p.decides("lead")
	contains(t, q.Text, "B (Sonnet) do not agree")
	p.says("a: Done.")
	rest(t, p.events)

	for _, restart := range []bool{false, true} {
		if restart {
			h.Close()
			h = connected(d.Needs)
			p.h = h
		}
		p.events = h.Take(t.Context(), Message{Conversation: p.id, Text: "And now?"})
		p.says("b: " + useCents)
		contains(t, p.says("a: Yes."), "Your adviser, B (Sonnet)")
		for _, ev := range rest(t, p.events) {
			if ev.Kind == VoiceStarted && ev.Voice == SeatSecond && ev.Facts.Model != "Sonnet" {
				t.Errorf("restart %v: it begins as %+v", restart, ev.Facts)
			}
		}
	}

	// Another choice is named as chosen until it has answered.
	p.events = h.Take(t.Context(), Message{Conversation: p.id, Text: "And now?", Second: &Voice{Engine: "b", Model: "b2"}})
	p.says("b: " + useCents)
	contains(t, p.says("a: Yes."), "Your adviser, B (B2)")
	rest(t, p.events)
}
