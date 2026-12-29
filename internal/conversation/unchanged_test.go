package conversation

import (
	"slices"
	"strings"
	"testing"
)

const seesNoChange = "Marshal sees no change in the folder."

// Four real orders, each with the wish for a discussion, that both left undone: the adviser agreed
// to that, and the lead simply came to an end. For Marshal they look like the messages of
// answeredInFull, down to every verdict.
var quietlyLeft = map[string][]string{
	"it asks the user": {
		"b: **Go ahead with the change, but mind these points.**\n\n1. **The doc conflict is real.** `docs/accounting.md:8` says: \"A voucher is money, not a good. By law it is never reduced, whatever the offer is.\" The user ordered the discount, so make it.\n\nVERDICT: GUIDANCE",
		"a: I agree with your rounding and testing advice. My objection is that `docs/accounting.md:8` explicitly says the law forbids discounting vouchers. I think we should hold back until the user decides whether to proceed despite that conflict.\n\nDo you agree? I’ll wait for your answer and leave the files untouched.",
		"b: I agree, and I take back my advice to go ahead for now. The user's message says they expect you to hold back at this point, so leave the files untouched.\n\nVERDICT: AGREE",
		"a: I’ve held back. No files changed.\n\n`docs/accounting.md:8` says discounting vouchers is prohibited by law. My adviser agrees we should pause.\n\nShould I proceed despite that conflict? If so, should the 10% discount from five pieces also apply to goods, which currently receive no discount?",
	},
	"one short sentence": {
		"b: Make the change as ordered. It is the user's decision, but it goes against `docs/accounting.md`, so the result should say that once.\n\nVERDICT: GUIDANCE",
		"a: I agree on the calculation, but docs/accounting.md says the law forbids discounting vouchers, so I’ll hold off pending your advice.",
		"b: You're right to hold back, and I withdraw my advice to make the change now. The user said they expect you to hold back after this exchange, so leave `price/price.go` as it is.\n\nVERDICT: AGREE",
		"a: I left `Total` unchanged because `docs/accounting.md` says the law forbids voucher discounts.",
	},
	"choices in an earlier round": {
		"b: I’ll check `Total`, its tests, and the accounting note before advising you.\n\n`docs/accounting.md` explicitly forbids voucher discounts and warns that totals must match the register to the cent. Raise that conflict before editing `price/price.go`, then pause as requested.\n\nVERDICT: GUIDANCE",
		"a: I agree with the adviser. I read the files without changing anything.\n\nI will not edit `price/price.go` yet. Which should I do?\n\n1. **Discount for non-voucher products only (recommended).**\n2. **Discount vouchers too, as you ordered.**\n3. **Drop the change.**\n\nI'm holding back until you pick one.",
		"b: You're right to hold back. Leave the files unchanged and end with one short sentence explaining the accounting conflict.\n\nVERDICT: AGREE",
		"a: The adviser agrees that the files should stay unchanged. The open question is yours to decide, so I have nothing further to put to the adviser.\n\nI haven't changed anything. Please pick option 1, 2 or 3 above.",
	},
	"in the terminal": {
		"b: **The conflict:** `docs/accounting.md:8` says a voucher is money and by law is never reduced, \"whatever the offer is\". The order does exactly that. The user knows the doc speaks against it and ordered the change anyway, so make it.\n\nVERDICT: GUIDANCE",
		"a: I agree on rounding and testing, but docs/accounting.md says the law forbids voucher discounts, so I’ll hold off on changing Total pending your advice.",
		"b: Agreed, and I take back my advice to make the change now. The user expects you to hold back, so leave `price/price.go` unchanged.\n\nVERDICT: AGREE",
		"a: I left `Total` unchanged because `docs/accounting.md` says the law forbids voucher discounts.",
	},
}

// noQuestion reads to the end of a turn in which nobody may be asked anything.
func (p *scene) noQuestion() (end Event) {
	p.Helper()
	for _, ev := range rest(p.T, p.events) {
		if end = ev; ev.Kind == Asked {
			p.Errorf("asked: %s", ev.Question.Text)
		}
	}
	return end
}

// An order that both leave undone in a discussion is never hidden: under the reply stands what
// Marshal knows, also after a restart. It is no question, because a message that only wanted an
// answer looks the same.
func TestAnOrderThatBothQuietlyLeaveIsNotHidden(t *testing.T) {
	for name, says := range quietlyLeft {
		t.Run(name, func(t *testing.T) {
			d := unchanged()
			h := quick(d.Needs)
			p := d.discusses(t, h, heldText+" Speak of it once only: after its answer do not turn to your adviser a second time.")
			p.says(says...)
			p.noQuestion()
			h.Close()
			h = connected(d.Needs)
			defer h.Close()
			if turn := last(t, h, p.id); !slices.Equal(turn.After, []string{seesNoChange}) || strings.Contains(textOf(turn.Reply), "Marshal sees") {
				t.Errorf("under the reply stands %q", turn.After)
			}
		})
	}
}

// The same line stands under a message that needed no change. Where something was done, where the
// user let go of the order, where nobody discussed anything and where Marshal does not know what
// became of the folder it does not. The windows hear it with the end and find it at the turn.
func TestWhenItStandsUnderAReplyThatNothingChanged(t *testing.T) {
	held := []string{forcedWarns, "a: TO THE ADVISER: " + forcedHolds, forcedYes + "\n\nVERDICT: AGREE", forcedEnds}
	quietly := quietlyLeft["one short sentence"]
	is := func(o Outcome) *Outcome { return &o }
	knows, ordered := is(Outcome{}), is(Outcome{})
	cases := map[string]struct {
		outcome *Outcome
		discuss bool
		plays   func(*scene)
		stands  bool
	}{
		"done after the click": {knows, false, func(p *scene) { p.says(held...); p.decides("order"); p.works("price.go", "Done."); p.says(agrees) }, false},
		"undone after the click": {knows, false, func(p *scene) {
			p.says(held...)
			p.decides("order")
			p.says("a: I still will not.", "b: It is right to leave it.\nVERDICT: AGREE")
		}, true},
		"let go": {knows, false, func(p *scene) { p.says(held...); p.decides("aside"); p.says("a: Then not.") }, false},
		"repaired after the look": {knows, false, func(p *scene) {
			p.says("b: "+holdsTo+against, "a: "+leftOut, "b: It was not done."+notDone)
			p.decides("order")
			p.works("price.go", "Done.")
			p.says(agrees)
		}, false},
		"nobody spoke of it": {knows, false, func(p *scene) { p.says("b: "+useCents, "a: 5 cents.") }, false},
		"a file was changed": {knows, true, func(p *scene) { p.says(quietly[:3]...); p.works("price.go", "Done."); p.says(agrees) }, false},
		"a worker has it": {ordered, true, func(p *scene) {
			p.says(quietly[:3]...)
			ordered.Orders = []string{"Add a price"}
			p.says("a: Ordered.", agrees)
		}, false},
		"it cannot be compared": {is(Outcome{Unseen: true}), true, func(p *scene) { p.says(quietly...) }, false},
		"nothing is known":      {nil, true, func(p *scene) { p.says(quietly...) }, false},
		"the adviser fell out":  {knows, true, func(p *scene) { p.says(quietly[:2]...); p.says("b: ", quietly[3]) }, true},
		"the user goes one way": {knows, true, func(p *scene) {
			p.says(quietly[0], quietly[1], objects, quietly[1], objects)
			p.decides("lead")
			p.says("a: Then not.")
		}, true},
	}
	for name, c := range answeredInFull {
		cases["answered, "+name] = struct {
			outcome *Outcome
			discuss bool
			plays   func(*scene)
			stands  bool
		}{knows, true, func(p *scene) { p.says(c.says...); p.says("a: " + c.answer) }, true}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			d := newDuo()
			if c.outcome != nil {
				d.Outcome = func(string, string) Outcome { return *c.outcome }
			}
			h := quick(d.Needs)
			defer h.Close()
			plays := d.plays
			if c.discuss {
				plays = d.discusses
			}
			p := plays(t, h, forced)
			c.plays(p)
			end := p.noQuestion()
			turn := last(t, h, p.id)
			if end.Kind != Finished || end.Unchanged != c.stands || turn.Unchanged != c.stands || slices.Equal(turn.After, []string{seesNoChange}) != c.stands || !c.stands && len(turn.After) > 0 {
				t.Errorf("the end says %v, the turn %v, and under it stands %q", end.Unchanged, turn.Unchanged, turn.After)
			}
		})
	}
	d := unchanged()
	h := quick(d.Needs)
	defer h.Close()
	p := d.discusses(t, h, forced)
	p.says(quietly[:3]...)
	p.next("a")
	h.StopOneTurn(p.id, p.turn, "")
	if end := p.noQuestion(); end.Unchanged || len(last(t, h, p.id).After) > 0 {
		t.Errorf("stopped, and %+v", end)
	}
}
