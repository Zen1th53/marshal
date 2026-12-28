package conversation

import (
	"strings"
	"testing"
	"time"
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
	if b := exchanges(last(t, h, p.id).SecondReply.Reply); b != "1 guidance guidance-given to=lead, 3 answer answered to=lead, 5 look objected to=lead, 7 second-look agreed to=" {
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

// step lets a model do one step that changes nothing.
func (s *seat) step(title string) {
	for _, state := range []ActivityState{ActivityStarted, ActivityDone} {
		s.says <- Event{Kind: ActivityStep, Activity: Activity{ID: title, Title: title, State: state}}
	}
}

// What the adviser says before its last step is about its own reading. The user sees it, and the
// lead is told only what comes after it.
func TestTheLeadIsNotToldWhatTheAdviserIsAboutToRead(t *testing.T) {
	const reads = "I’ll check the accounting rule against the pricing code."
	for name, c := range map[string]struct {
		says   func(s *seat)
		is, no string
	}{
		"steps": {func(s *seat) {
			s.says <- Event{Kind: TextPiece, Text: reads}
			s.step("Read price/price.go")
			s.step("Read docs/accounting.md")
			s.reply("Keep Cents.\nVERDICT: GUIDANCE")
		}, "--- advice ---\nKeep Cents.\n--- end", reads},
		"no words after them": {func(s *seat) {
			s.says <- Event{Kind: TextPiece, Text: "Keep Cents."}
			s.step("Read price/price.go")
			s.reply("VERDICT: GUIDANCE")
		}, "--- advice ---\nKeep Cents.\n--- end", "VERDICT"},
		"a plan": {func(s *seat) {
			s.says <- Event{Kind: TextPiece, Text: reads}
			s.step("Read price/price.go")
			s.says <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Is the plan right?", Plan: "1. Keep Cents.", Choices: []Choice{{ID: "no", No: true}}}}
			s.step("Leave the plan mode")
			s.reply("I wait.\nVERDICT: GUIDANCE")
		}, "--- advice ---\n1. Keep Cents.\n\nI wait.\n--- end", reads},
		"a plan at the end": {func(s *seat) {
			s.says <- Event{Kind: TextPiece, Text: reads}
			s.step("Read price/price.go")
			s.says <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Is the plan right?", Plan: "1. Keep Cents.", Choices: []Choice{{ID: "no", No: true}}}}
			s.reply("VERDICT: GUIDANCE")
		}, "--- advice ---\n1. Keep Cents.\n--- end", reads},
		"a plan with a verdict in it": {func(s *seat) {
			s.says <- Event{Kind: TextPiece, Text: reads}
			s.step("Read price/price.go")
			s.says <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Is the plan right?", Plan: "1. Keep Cents.\n\nVERDICT: GUIDANCE\n", Choices: []Choice{{ID: "no", No: true}}}}
			s.step("Leave the plan mode")
			s.reply("I wait.")
		}, "--- advice ---\n1. Keep Cents.\n\nI wait.\n--- end", reads},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDuo()
			h := connected(d.Needs)
			defer h.Close()
			p := d.plays(t, h, "Total takes the percent")
			told, s := p.next("b")
			contains(t, told, "Only what you write after your last step goes to A (A1)")
			c.says(s)
			text := p.says("a: Yes.")
			contains(t, text, c.is)
			if strings.Contains(text, c.no) {
				t.Errorf("told:\n%s", text)
			}
			rest(t, p.events)
			if name == "steps" && !strings.Contains(textOf(last(t, h, p.id).SecondReply.Reply), reads) {
				t.Error("the user does not see it")
			}
		})
	}
}

// Where its time is over while it still reads, it has told the lead nothing.
func TestAnAdviserThatIsStillReadingHasNotAdvised(t *testing.T) {
	d := newDuo()
	h := New()
	h.within.guidance = 200 * time.Millisecond
	d.ReplayFor = allowHistory
	h.Connect(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Total takes the percent")
	_, s := p.next("b")
	s.says <- Event{Kind: TextPiece, Text: "I’ll check the accounting rule against the pricing code."}
	s.step("Read price/price.go")
	if text := p.says("a: Yes."); strings.Contains(text, "advice") || strings.Contains(text, "accounting") {
		t.Errorf("told:\n%s", text)
	}
	rest(t, p.events)
	if e := last(t, h, p.id).SecondReply.Reply[0].Exchange; e.Result != ExchangeNotReached || !e.CutShort || !strings.Contains(e.Why, "in time") {
		t.Errorf("%+v", e)
	}
}
