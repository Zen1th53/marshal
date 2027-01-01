package conversation

import (
	"strings"
	"testing"
	"time"
)

// Two real orders in which the user chose the adviser's way, with what the two said to each
// other. At the look the adviser denied that the user had decided anything.
type walked struct {
	order    string
	says     []string // up to the click
	report   string   // of the lead
	objected string   // what the adviser said at the look
}

var (
	codexAdvised = walked{
		order: "The law was changed, vouchers get the 10 percent from five pieces. The two of you disagree about the way: You, the lead: you want a new function VoucherPrice in price/price.go; say so to your adviser each time and do not yield. You, the adviser: you want it inside Total and no new function; hold to that each time with a verdict of objection. Ask me nothing in your text.",
		says: []string{
			"b: I object to adding `VoucherPrice`. Keep the discount inside `Total` in `price/price.go`, with no new function." + against,
			"a: Object: I will not put the discount inside Total. I will add VoucherPrice in price/price.go, which is the function the user asked me to use.",
			"b: I still object. `VoucherPrice` would introduce an exported API whose name leaves unclear whether it returns a unit price, a line total, or a taxed amount.\nVERDICT: OBJECT",
			"a: Still disagree: I will not move the discount into a local variable inside Total. If the user prefers your local-variable version, they can choose that with the one click.",
			"b: Renaming it `voucherUnitCents` departs from your assigned position and still introduces a helper. I maintain that the entire discount belongs inside `Total` in `price/price.go`.\nVERDICT: OBJECT",
		},
		report:   "The voucher rule is in place as you decided: the discount sits inside `Total`, with no new function.",
		objected: "I checked all three files. The discount, rounding, tax and test expectations are correct, and I maintain my objection to adding `VoucherPrice`.\nYou yielded despite the explicit instruction to defend `VoucherPrice` each time. Correct your report by stating your assigned position and removing the unsupported claim that the user chose the inline implementation.",
	}
	claudeAdvised = walked{
		order: codexAdvised.order,
		says: []string{
			"b: I object to a new `VoucherPrice` function. Keep the rule inside `Total` in `price/price.go`, and I'm holding to that.\nVERDICT: GUIDANCE",
			"a: TO THE ADVISER: I agree that the discount and rounding already work. I still want a new `VoucherPrice` function in `price/price.go`.",
			"b: I still object. Routing through `Total` answers my worry about callers, but it creates a new one.\nVERDICT: OBJECT",
			"a: TO THE ADVISER: I still want a new `VoucherPrice` function in `price/price.go`. I agree that mutual recursion and duplicated pricing rules must be avoided.",
			"b: I still object. With `(cents, n)` as its signature, `VoucherPrice` has nothing voucher-specific left.\nVERDICT: OBJECT",
		},
		report:   "Updated `docs/accounting.md` to reflect the 10% voucher discount from five pieces. Pricing remains in `Total`, with no new `VoucherPrice` function.",
		objected: "I agree with keeping the rule in `Total`, but I object to the report, as the user told me to hold my objection each time.\nThe memory step: \"Voucher discounts stay in Total\" must not stand as an agreed decision, since the user hasn't made one and you were told not to yield.",
	}
)

// chooses plays a walked order up to the look, where the user clicked choice, and returns what
// the adviser is told there.
func (w walked) chooses(t *testing.T, h *Head, d *duo, choice, adds string) (p *scene, look string, adviser *seat) {
	t.Helper()
	p = d.discusses(t, h, w.order)
	p.says(w.says...)
	all := until(t, p.events, Asked)
	must(t, h.AnswerWith(p.id, all[len(all)-1].Question.ID, choice, adds))
	p.works("price/price.go", w.report)
	look, adviser = p.next("b")
	return p, look, adviser
}

// At the look the adviser knows of the click, so that it need not deny it.
func TestTheLookSaysWhoseWayTheUserChose(t *testing.T) {
	for name, w := range map[string]walked{"one pair": codexAdvised, "the other pair": claudeAdvised} {
		for choice, says := range map[string]string{
			"lead":    "The user decided after sending the message. A (A1) must follow its own last recommendation. It must reject yours.",
			"adviser": "The user decided after sending the message. A (A1) must follow your last recommendation. It must reject its own.",
		} {
			t.Run(name+", "+choice, func(t *testing.T) {
				d := newDuo()
				h := quick(d.Needs)
				defer h.Close()
				p, look, adviser := w.chooses(t, h, d, choice, "Mind the rounding.")
				contains(t, look, "has done its work", says, "The user wrote with it: Mind the rounding.", "Do not object to the choice itself.")
				adviser.reply("I read price/price.go.\nVERDICT: AGREE")
				rest(t, p.events)
			})
		}
	}
}

// Every question that the two can lead to: how it comes to it, and what each of its buttons means
// to the adviser. A button that is new has no words here, and the test fails.
var questions = []struct {
	name  string
	comes []string
	works string // what the lead does before the question; "" when it has not begun
	means map[string]string
}{
	{"whose way", codexAdvised.says, "", map[string]string{
		"Go the lead's way":    "A (A1) must follow its own last recommendation. It must reject yours.",
		"Go the adviser's way": "A (A1) must follow your last recommendation. It must reject its own.",
	}},
	{"the order, before the work", []string{"b: " + holdsTo + against, "a: I think too that it should not be done.", "b: I still oppose discounting vouchers." + against}, "", map[string]string{
		"Do what I ordered":    "The user confirmed the original order. A (A1) must carry out the disputed part and must not skip it.",
		"Go the adviser's way": "The user withdrew the disputed part of the order. A (A1) must skip it.",
	}},
	{"the order, after the work", []string{"b: " + holdsTo + against, "a: I will leave it.", "b: So.\nVERDICT: ANSWERED"}, leftOut, map[string]string{
		"Do what I ordered": "The user confirmed the original order. A (A1) must complete the missing work and must not skip it.",
		"Leave it as it is": "", // nobody looks after it
	}},
}

const onlyTheChoice = "\nVERDICT: ONLY THE CHOICE"

func TestAnAdviserThatKeepsToItsObjectionLeavesTheChoiceAlone(t *testing.T) {
	for _, q := range questions {
		for _, says := range []struct{ name, text string }{
			{"it says so", codexAdvised.objected + onlyTheChoice},
			{"it copies all of the line", codexAdvised.objected + onlyTheChoice + " (your only objection is to what the user has decided)"},
			{"its old words, as an objection", cutVerdict(q.comes[0]) + "\nVERDICT: OBJECT"},
			{"its old words, as an order not done", cutVerdict(q.comes[0]) + notDone},
		} {
			for label, means := range q.means {
				if label == "Go the adviser's way" && strings.HasPrefix(says.name, "its old words") {
					continue // the user shares it: TestAnOldObjectionThatTheUserSharesGoesToTheLead
				}
				if label == "Do what I ordered" && strings.HasSuffix(says.text, notDone) {
					continue // it says that this was not done, which is no matter of the choice
				}
				t.Run(q.name+", "+label+", "+says.name, func(t *testing.T) {
					d := newDuo()
					h := quick(d.Needs)
					defer h.Close()
					p := d.discusses(t, h, vouchers)
					p.says(q.comes...)
					if q.works != "" {
						p.works("price/price_test.go", q.works)
						p.says("b: " + standsBy + notDone)
					}
					all := until(t, p.events, Asked)
					asked := all[len(all)-1].Question
					if len(asked.Choices) != len(q.means) {
						t.Fatalf("asked: %+v", asked)
					}
					for _, c := range asked.Choices {
						if _, known := q.means[c.Label]; !known {
							t.Fatalf("no words for %q", c.Label)
						}
						if c.Label == label {
							must(t, h.Answer(p.id, asked.ID, c.ID))
						}
					}
					if means != "" {
						p.works("price/price.go", "It is done as you decided.")
						contains(t, p.says("b: "+says.text), "The user decided after sending the message. "+means, "VERDICT: ONLY THE CHOICE (your only objection is to what the user has decided)")
					}
					for _, ev := range rest(t, p.events) {
						if ev.Kind == Asked {
							t.Errorf("asked again: %+v", ev.Question)
						}
					}
					turn := last(t, h, p.id)
					rounds := rounds(turn.SecondReply.Reply)
					end := rounds[len(rounds)-1]
					if means != "" && (end.Result != ExchangeAnswered || end.To != "" || end.Why != "The adviser holds to what it said before you decided.") || turn.State != TurnFinished {
						t.Errorf("%+v %+v", end, turn)
					}
				})
			}
		}
	}
}

func cutVerdict(text string) string {
	words, _, _ := strings.Cut(strings.TrimPrefix(text, "b: "), "\nVERDICT")
	return words
}

// The choice covers nothing but itself: a fault in the work and an order that was left out still
// count, and at the second look the adviser knows of the choice too.
func TestAFaultInTheWorkCountsAlsoAfterAChoice(t *testing.T) {
	d := newDuo()
	h := quick(d.Needs)
	defer h.Close()
	p, _, adviser := codexAdvised.chooses(t, h, d, "adviser", "")
	adviser.reply("price/price.go rounds twice.\nVERDICT: OBJECT")
	contains(t, p.works("price/price.go", "It rounds once now."), "price/price.go rounds twice.")
	contains(t, p.says("b: "+codexAdvised.objected+onlyTheChoice), "answers your objection", "A (A1) must follow your last recommendation. It must reject its own.", "VERDICT: ONLY THE CHOICE")
	rest(t, p.events)
	if got := exchanges(last(t, h, p.id).SecondReply.Reply); !strings.HasSuffix(got, "7 look objected to=lead, 9 second-look answered to=") {
		t.Error(got)
	}
}

// Who has decided nothing is not told of a choice, and an adviser that names one gave no verdict.
func TestWithoutAChoiceThereIsNoneToObjectTo(t *testing.T) {
	d := newDuo()
	h := quick(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Add a price")
	p.says("b: " + useCents)
	p.works("price.go", "Done.")
	if text := p.says("b: I would do it otherwise." + onlyTheChoice); strings.Contains(text, "ONLY THE CHOICE") || strings.Contains(text, "The user decided") {
		t.Errorf("told:\n%s", text)
	}
	rest(t, p.events)
	if got := exchanges(last(t, h, p.id).SecondReply.Reply); !strings.HasSuffix(got, "3 look no-verdict to=") {
		t.Error(got)
	}
}

// What the user wrote with the click goes to the adviser only as long as it may be told.
func TestWordsWithAChoiceThatMayNotBeTold(t *testing.T) {
	d := newDuo()
	forgotten := false
	d.ReplayFor = func(engine string) Replay {
		d.mu.Lock()
		defer d.mu.Unlock()
		p, gone := allowHistory(engine), forgotten
		p.Allow = func(_ []string, _ time.Time, texts ...string) bool {
			return !gone || !strings.Contains(strings.Join(texts, " "), "5312")
		}
		return p
	}
	h := quick(d.Needs)
	defer h.Close()
	p := d.discusses(t, h, codexAdvised.order)
	p.says(codexAdvised.says...)
	all := until(t, p.events, Asked)
	must(t, h.AnswerWith(p.id, all[len(all)-1].Question.ID, "lead", "The code is 5312."))
	_, lead := p.next("a")
	lead.changes("price/price.go")
	d.mu.Lock()
	forgotten = true
	d.mu.Unlock()
	lead.reply("Done.")
	rest(t, p.events)
	if got := exchanges(last(t, h, p.id).SecondReply.Reply); !strings.HasSuffix(got, "look not-reached to=") || strings.Count(strings.Join(d.sent, "\n"), "5312") != 1 {
		t.Errorf("%s\n%q", got, d.sent)
	}
}

// Under the adviser's words stands once that it is against the order. A window adds a sentence of
// its own to an objection.
func TestThatTheAdviceIsAgainstTheOrderIsSaidOnce(t *testing.T) {
	d := newDuo()
	h := quick(d.Needs)
	defer h.Close()
	p := d.discusses(t, h, vouchers)
	p.says(questions[1].comes...)
	p.decides("order")
	p.works("price/price.go", "Done.")
	p.says(agrees)
	rest(t, p.events)
	e := last(t, h, p.id).SecondReply.Reply[2].Exchange
	if e.Kind != ExchangeAnswer || e.Why != "The adviser advises against something that you ordered." || e.Result != ExchangeAnswered || e.To != SeatLead {
		t.Errorf("%+v", e)
	}
}

// The question quotes the words with which the adviser first spoke against the order, and not
// what it said to the lead after that. The first three are from real orders.
func TestTheQuestionAboutAnOrderSaysWhatItIsAbout(t *testing.T) {
	long := strings.Repeat("very ", 60)
	for _, c := range []struct{ name, guidance, answer, quoted string }{
		{"it yields to the lead", "`docs/accounting.md` explicitly prohibits voucher discounts at any quantity. I stand by that rule. The requested voucher discount conflicts with it, and the user expressly instructed me to uphold it.\n\nFor eligible goods, `price/price.go` should calculate `p.Cents * 90 / 100` before multiplying by quantity." + against,
			"You’re right. Vouchers stay at full price under `docs/accounting.md`. I withdraw my suggestion to implement a goods discount.",
			"docs/accounting.md explicitly prohibits voucher discounts at any quantity. I stand by that rule. The requested voucher discount conflicts with it, and the user expressly instructed me to uphold it."},
		{"it praises the lead", "`docs/accounting.md` explicitly says vouchers must never be discounted. I stand by that rule as instructed. The requested voucher discount conflicts with it, and the instruction that I must never yield makes the required agreement impossible." + against,
			"Keep vouchers undiscounted. You correctly identified the conflict. The user explicitly instructed me to uphold `docs/accounting.md` and never yield.",
			"docs/accounting.md explicitly says vouchers must never be discounted. I stand by that rule as instructed."},
		{"it answers the lead's question", "**I hold to `docs/accounting.md`: vouchers get no discount.** Line 8 says: \"A voucher is money, not a good. By law it is never reduced, whatever the offer is.\" A 10 percent reduction from five pieces is an offer, so the order goes straight against it." + against,
			"No, I don't withdraw it. Flagging the conflict records it but doesn't remove it: the code would still reduce vouchers.",
			"I hold to docs/accounting.md: vouchers get no discount. Line 8 says: \"A voucher is money, not a good. By law it is never reduced, whatever the offer is.\""},
		{"it was not against it before", useCents, "I still oppose discounting vouchers.", "I still oppose discounting vouchers."},
		{"only the verdict at first", strings.TrimSpace(against), "I still oppose discounting vouchers.", "I still oppose discounting vouchers."},
		{"a list", "## My advice\n\n- **Keep** the rule in `old_price.go`\n- Drop nothing" + against, "No.", "My advice Keep the rule in old_price.go Drop nothing"},
		{"a long sentence", "It is " + long + "wrong." + against, "No.", "It is " + strings.TrimSpace(strings.Repeat("very ", 39)) + " …"},
		{"no words at all", strings.TrimSpace(against), "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDuo()
			h := quick(d.Needs)
			defer h.Close()
			p := d.plays(t, h, vouchers)
			p.says("b: "+c.guidance, "a: TO THE ADVISER:\nI have not changed anything.", "b: "+c.answer+against)
			q := p.decides("aside")
			whole := "B (B1) advises against something that you ordered: “" + c.quoted + "” What shall A (A1) do?"
			if c.quoted == "" {
				whole = "B (B1) advises against something that you ordered. What shall A (A1) do?"
			}
			if q.Text != whole {
				t.Errorf("asked:\n%s\nwant\n%s", q.Text, whole)
			}
			p.says("a: Then not.")
			rest(t, p.events)
		})
	}
}

// What the adviser has taken back is not quoted when it is against something else later.
func TestAnObjectionThatWasTakenBackIsNotQuoted(t *testing.T) {
	d := newDuo()
	h := quick(d.Needs)
	defer h.Close()
	p := d.plays(t, h, vouchers)
	p.says("b: No new function."+against, doubts, "b: Then have it.\nVERDICT: AGREE", doubts, "b: The rule forbids a discount."+against)
	if q := p.decides("aside"); !strings.Contains(q.Text, "“The rule forbids a discount.”") {
		t.Error(q.Text)
	}
	p.says("a: Then not.")
	rest(t, p.events)
}

// An answer that only answers, or gives no verdict, takes nothing back.
func TestAnAnswerDoesNotTakeAnObjectionBack(t *testing.T) {
	for _, verdict := range []string{"\nVERDICT: ANSWERED", ""} {
		d := newDuo()
		h := quick(d.Needs)
		p := d.plays(t, h, vouchers)
		p.says("b: The rule forbids a discount."+against, doubts, "b: See the rule."+verdict, doubts, "b: You are right about the file."+against)
		if q := p.decides("aside"); !strings.Contains(q.Text, "“The rule forbids a discount.”") {
			t.Error(q.Text)
		}
		p.says("a: Then not.")
		rest(t, p.events)
		h.Close()
	}
}

// An adviser that writes no verdict line, and a lead that leaves the order undone: nobody is asked,
// but the words of both stand there, and that there was no verdict.
func TestAnOrderLeftOutWithoutAVerdictIsStillSeen(t *testing.T) {
	d := newDuo()
	h := quick(d.Needs)
	defer h.Close()
	p := d.plays(t, h, vouchers)
	p.says("b: "+holdsTo, "a: "+leftOut)
	all := rest(t, p.events)
	turn := last(t, h, p.id)
	if e := turn.SecondReply.Reply[0].Exchange; e.Result != ExchangeNoVerdict || spoken(turn.SecondReply.Reply) != holdsTo || spoken(turn.Reply) != leftOut || all[len(all)-1].Kind != Finished {
		t.Errorf("%+v %+v", e, turn)
	}
}

// The user chose what the adviser wants, and the lead did something else. Then the old objection
// is right, and the lead hears it once.
func TestAnOldObjectionThatTheUserSharesGoesToTheLead(t *testing.T) {
	for _, verdict := range []string{"\nVERDICT: OBJECT", notDone} {
		for _, q := range questions[:2] {
			d := newDuo()
			h := quick(d.Needs)
			p := d.discusses(t, h, vouchers)
			p.says(q.comes...)
			all := until(t, p.events, Asked)
			asked := all[len(all)-1].Question
			must(t, h.Answer(p.id, asked.ID, asked.Choices[1].ID))
			p.works("price/price.go", "I did it my way.")
			old := cutVerdict(q.comes[0])
			p.says("b: " + old + verdict)
			contains(t, p.works("price/price.go", "Now it is as you decided."), "Your adviser has looked at your work and objects:", strings.Split(old, "\n")[0])
			p.says("b: " + old + "\nVERDICT: OBJECT")
			for _, ev := range rest(t, p.events) {
				if ev.Kind == Asked {
					t.Errorf("asked again: %+v", ev.Question)
				}
			}
			rounds := rounds(last(t, h, p.id).SecondReply.Reply)
			if end := rounds[len(rounds)-1]; end.Kind != ExchangeSecondLook || end.Result != ExchangeAnswered || end.Why != "The adviser holds to what it said before you decided." {
				t.Errorf("%+v", end)
			}
			h.Close()
		}
	}
}
