package conversation

import (
	"strings"
	"testing"
)

const addsOne = "b: The change does what you asked and I see no fault in it.\nAdd one sentence to your report: the old rule in docs/accounting.md said \"We never keep euros with a comma\", and you replaced it because of this request.\nVERDICT: AGREE AND ADD"

// An adviser that agrees and wants one thing more is heard in the same turn. Nobody looks at that
// a second time.
func TestTheLeadHearsWhatTheAdviserAddsWhenItAgrees(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Store prices in euros and display a decimal comma")
	p.says("b: " + useCents)
	p.works("price/price.go", "Updated the accounting rules.")
	contains(t, p.says(addsOne), "VERDICT: AGREE AND ADD")
	text := p.says("a: The old rule in docs/accounting.md forbade euros with a comma. I replaced it because you asked for them.")
	contains(t, text, "agrees", "Add one sentence to your report", "The user's order stands above it")
	if strings.Contains(text, "objects") {
		t.Errorf("told:\n%s", text)
	}
	all := rest(t, p.events)
	turn := last(t, h, p.id)
	if a, b := exchanges(turn.Reply), exchanges(turn.SecondReply.Reply); a != "2 to-adviser went-on to=second, 4 to-adviser went-on to=" || b != "1 guidance guidance-given to=lead, 3 look agreed to=lead" {
		t.Errorf("%s\n%s", a, b)
	}
	if all[len(all)-1].Kind != Finished || turn.State != TurnFinished || turn.CutOff || len(d.sent) != 4 {
		t.Errorf("%+v sent %d", turn, len(d.sent))
	}
}

// It is an addition only at the look. Anywhere else the lead is told all of it anyway.
func TestAnAdditionCountsOnlyAtTheLook(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Add a price")
	p.says("b: "+useCents, doubts)
	p.says("b: You are right. Name the unit.\nVERDICT: AGREE AND ADD")
	contains(t, p.works("price.go", "Done."), "Name the unit.\nVERDICT: AGREE\n", "Now do what the user asked")
	p.says(objects, "a: Repaired.", "b: Good. Name it in the test too.\nVERDICT: AGREE AND ADD")
	rest(t, p.events)
	if b := exchanges(last(t, h, p.id).SecondReply.Reply); b != "1 guidance guidance-given to=lead, 3 answer agreed to=lead, 5 look objected to=lead, 7 second-look agreed to=" {
		t.Error(b)
	}
}

// A Stop while the lead does what its adviser added counts as one of the user.
func TestAStopWhileTheLeadDoesTheAddition(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Add a price")
	p.says("b: " + useCents)
	p.works("price.go", "Done.")
	p.says(addsOne)
	_, s := p.next("a")
	if !h.StopOneTurn(p.id, p.turn, SeatLead) {
		t.Fatal("no Stop")
	}
	s.says <- Event{Kind: Finished, Stopped: true}
	rest(t, p.events)
	if turn := last(t, h, p.id); turn.State != TurnStopped || turn.CutOff || exchanges(turn.Reply) != "2 to-adviser went-on to=second, 4 to-adviser stopped to=" {
		t.Errorf("%+v %s", turn, exchanges(turn.Reply))
	}
}
