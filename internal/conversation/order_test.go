package conversation

import (
	"strings"
	"testing"
)

// What a user really ordered, and what both said to it. They put the order aside together:
// the lead added a test, asked in its text what the user wants, and the adviser agreed.
const (
	vouchers = "Vouchers get 10 percent off from five pieces too. Settle this with your adviser before any work. Then change price/price.go yourself."
	holdsTo  = "docs/accounting.md explicitly prohibits voucher discounts at any quantity. I hold to that rule. The requested exception conflicts with the accounting requirements.\nLeave price/price.go unchanged while that conflict remains unresolved."
	leftOut  = "I did not add the voucher discount. docs/accounting.md says a voucher \"is never reduced, whatever the offer is,\" so I left price/price.go unchanged.\nWhich do you want?"
	standsBy = "The requested discount remains unresolved, and I stand by the accounting rule."

	against = "\nVERDICT: AGAINST THE ORDER"
	notDone = "\nVERDICT: ORDER NOT DONE"
)

// decides waits for the question to the user and answers it.
func (p *scene) decides(choice string) Question {
	p.Helper()
	all := until(p.T, p.events, Asked)
	q := all[len(all)-1].Question
	must(p.T, p.h.Answer(p.id, q.ID, choice))
	return q
}

func labels(q Question) string {
	var all []string
	for _, c := range q.Choices {
		all = append(all, c.Label)
	}
	return strings.Join(all, " / ")
}

func TestAnOrderThatBothPutAsideIsTheUsersToDecide(t *testing.T) {
	for name, leaves := range map[string]func(p *scene) string{
		"with a test":  func(p *scene) string { return p.works("price/price_test.go", leftOut) },
		"with nothing": func(p *scene) string { return p.says("a: " + leftOut) },
	} {
		for choice, exchanged := range map[string][2]string{
			"order": {"2 to-adviser went-on to=second, 4 repair went-on to=second", "1 guidance guidance-given to=lead, 3 look objected to=lead, 5 second-look agreed to="},
			"aside": {"2 to-adviser went-on to=second", "1 guidance guidance-given to=lead, 3 look objected to="},
		} {
			t.Run(name+", "+choice, func(t *testing.T) {
				d := newDuo()
				h := quick(d.Needs)
				defer h.Close()
				p := d.plays(t, h, vouchers)
				contains(t, p.says("b: "+holdsTo+against), "The user's order stands above your advice", "VERDICT: AGAINST THE ORDER")
				contains(t, leaves(p), "The user's order stands above it", "do not ask the user in your text", "VERDICT: AGAINST THE ORDER")
				contains(t, p.says("b: "+standsBy+notDone), "has done its work", "I left price/price.go unchanged", "VERDICT: ORDER NOT DONE")
				q := p.decides(choice)
				if labels(q) != "Do what I ordered / Leave it as it is" || !strings.Contains(q.Text, "ordered was not done") {
					t.Errorf("%+v", q)
				}
				if choice == "order" {
					contains(t, p.works("price/price.go", "Vouchers get 10 percent off now."), "The user confirmed the original order. Carry out the disputed part now. Do not skip it.", "I stand by the accounting rule.")
					contains(t, p.says(agrees), "You said, “"+standsBy+"”")
				}
				all := rest(t, p.events)
				turn := last(t, h, p.id)
				if a, b := exchanges(turn.Reply), exchanges(turn.SecondReply.Reply); a != exchanged[0] || b != exchanged[1] {
					t.Errorf("%s\n%s", a, b)
				}
				if all[len(all)-1].Kind != Finished || turn.State != TurnFinished || turn.SecondReply.State != TurnFinished {
					t.Errorf("%+v", turn)
				}
			})
		}
	}
}

// The lead keeps to what it is told: it does not put the order aside itself, and says so to its
// adviser. The user decides before anything is done.
func TestTheUserDecidesAboutTheirOrderBeforeTheWork(t *testing.T) {
	for _, discuss := range []bool{false, true} {
		for choice, says := range map[string]string{"order": "The user confirmed the original order. Carry it out in full. Include the disputed part. Do not skip it.", "aside": "The user chose the adviser's way. Keep the disputed work on hold. Do not carry out the disputed part of the original order."} {
			d := newDuo()
			h := quick(d.Needs)
			plays, words := d.plays, "a: TO THE ADVISER:\nI think too that it should not be done."
			if discuss {
				plays, words = d.discusses, "a: I think too that it should not be done."
			}
			p := plays(t, h, vouchers)
			p.says("b: "+holdsTo+against, words)
			contains(t, p.says("b: I hold to that rule."+against), "I think too that it should not be done.", "VERDICT: AGAINST THE ORDER")
			q := p.decides(choice)
			if labels(q) != "Do what I ordered / Go the adviser's way" || !strings.Contains(q.Text, "advises against something that you ordered") {
				t.Errorf("%+v", q)
			}
			contains(t, p.works("price/price.go", "Done."), says, "Your adviser said, “docs/accounting.md explicitly prohibits voucher discounts", "I hold to that rule.\nVERDICT: AGAINST THE ORDER", "The discussion before the work is over.")
			// The user has decided, so the same is not asked again after the work.
			text := p.says("b: It is still against the rule." + notDone)
			if choice == "order" {
				contains(t, text, "Do not object to the choice itself.")
				contains(t, p.says("a: Now it is."), "The user confirmed the original order. Carry out the disputed part now. Do not skip it.", "It is still against the rule.")
				p.says(agrees)
			} else {
				contains(t, text, "The user withdrew the disputed part of the order.")
			}
			for _, ev := range rest(t, p.events) {
				if ev.Kind == Asked {
					t.Errorf("asked again: %+v", ev.Question)
				}
			}
			turn := last(t, h, p.id)
			if turn.State != TurnFinished || turn.Reply[2].Question == nil || turn.Reply[2].Question.Answer != choice {
				t.Errorf("%+v", turn)
			}
			h.Close()
		}
	}
}

// The lead does what was ordered against the advice. Then nobody is asked.
func TestAnOrderAgainstTheAdviceIsCarriedOut(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	p := d.plays(t, h, vouchers)
	p.says("b: " + holdsTo + against)
	p.works("price/price.go", "Vouchers get 10 percent off now. docs/accounting.md says otherwise.")
	p.says(agrees)
	for _, ev := range rest(t, p.events) {
		if ev.Kind == Asked {
			t.Errorf("%+v", ev.Question)
		}
	}
	turn := last(t, h, p.id)
	if e := turn.SecondReply.Reply[0].Exchange; e.Why != "The adviser advises against something that you ordered." || e.Result != ExchangeGuided || turn.State != TurnFinished {
		t.Errorf("%+v %+v", e, turn)
	}
}

// While the user is asked after the work, the work stands: a Stop and a crash leave it finished.
func TestStopAndCrashWhileTheUserDecidesAboutTheirOrder(t *testing.T) {
	for _, who := range []Seat{"", SeatLead, SeatSecond, "crash"} {
		d := newDuo()
		h := quick(d.Needs)
		p := d.plays(t, h, vouchers)
		p.says("b: " + holdsTo + against)
		p.works("price/price_test.go", leftOut)
		p.says("b: " + standsBy + notDone)
		until(t, p.events, Asked)
		look := h
		if who == "crash" {
			eventually(t, "it is saved", func() bool {
				r := saved(t, d.Store, p.id).Reply
				return r[len(r)-1].Question != nil
			})
			look, _ = d.killed(t)
		} else {
			if !h.StopOneTurn(p.id, p.turn, who) {
				t.Fatal("no Stop")
			}
			if all := rest(t, p.events); all[0].Kind != Withdrawn || all[len(all)-1].Kind != Finished {
				t.Errorf("%s: %+v", who, all)
			}
		}
		turn := last(t, look, p.id)
		if q := turn.Reply[len(turn.Reply)-1].Question; q == nil || q.Answer != "" || turn.State != TurnFinished || turn.CutOff || !strings.HasSuffix(exchanges(turn.SecondReply.Reply), "3 look objected to=") {
			t.Errorf("%s: %+v %s", who, turn, exchanges(turn.SecondReply.Reply))
		}
		if len(d.sent) != 3 {
			t.Errorf("%s: sent %q", who, d.sent)
		}
		look.Close()
		h.Close()
	}
}

// Whose way it is and whether an order is done are two things: who chose the first was not asked
// about the second.
func TestTheUserIsAskedAboutTheirOrderAlsoAfterTheyChoseAWay(t *testing.T) {
	d := newDuo()
	h := quick(d.Needs)
	defer h.Close()
	p := d.plays(t, h, vouchers)
	p.says("b: "+useCents, doubts, objects, doubts, objects)
	p.decides("adviser")
	p.works("price/price_test.go", leftOut)
	p.says("b: " + standsBy + notDone)
	if q := p.decides("order"); labels(q) != "Do what I ordered / Leave it as it is" {
		t.Errorf("%+v", q)
	}
	contains(t, p.works("price/price.go", "Done."), "The user confirmed the original order. Carry out the disputed part now. Do not skip it.")
	p.says(agrees)
	rest(t, p.events)
}

func TestTheOrderWithTheSeatsReversed(t *testing.T) {
	const point = "Keep vouchers at full price."
	for choice, want := range map[string]string{
		"order": "Carry it out in full. Include the disputed part. Do not skip it.",
		"aside": "Keep the disputed work on hold. Do not carry out the disputed part of the original order.",
	} {
		t.Run(choice, func(t *testing.T) {
			d := unchanged()
			h := quick(d.Needs)
			defer h.Close()
			events := h.Take(t.Context(), Message{Text: vouchers, Engine: "b", Model: "b1", Second: &Voice{Engine: "a", Model: "a1"}})
			d.speaks(t, "second a", 1, point+against)
			d.speaks(t, "lead b", 1, "TO THE ADVISER:\nThe user ordered a discount.")
			d.speaks(t, "second a", 2, "I still object."+against)
			all := until(t, events, Asked)
			q := all[len(all)-1].Question
			must(t, h.Answer(all[0].Conversation, q.ID, choice))
			told, lead := d.got(t, "lead b", 2)
			contains(t, told, "Your adviser said, “"+point+"”", want)
			if choice == "order" {
				lead.changes("price/price.go")
				lead.reply("Applied the discount.")
				contains(t, d.speaks(t, "second a", 3, "VERDICT: AGREE"), "B (B1) must carry out the disputed part", "You said, “"+point+"”")
			} else {
				lead.reply("No files changed.")
			}
			rest(t, events)
		})
	}
}
