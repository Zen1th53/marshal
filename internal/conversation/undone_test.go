package conversation

import (
	"strings"
	"testing"
)

// runs lets the lead run a command and say something then. The engine does not tell what a command
// changes.
func (p *scene) runs(command, text string) (told string) {
	p.Helper()
	told, s := p.next("a")
	s.says <- Event{Kind: ActivityStep, Activity: Activity{ID: command, Title: "Run " + command, State: ActivityStarted}}
	s.says <- Event{Kind: ActivityStep, Activity: Activity{ID: command, State: ActivityDone}}
	s.reply(text)
	return told
}

// Two real repairs that were made with a command, and one in which nothing changed. The second
// look is told what the folder says, as the first one is.
func TestTheSecondLookKnowsWhatACommandChanged(t *testing.T) {
	for name, c := range map[string]struct {
		before, after string // what changed in the folder since the message, at each look
		command, says string // the repair
		told          string
	}{
		"a date added by a command": {"black.txt: added, +1 -0\n\nblack.txt\n+ Black tea is fully oxidized.", "black.txt: added, +1 -0\n\nblack.txt\n+ 2026-12-28 Black tea is fully oxidized.",
			"sed -i '1s/^/2026-12-28 /' black.txt", "The adviser's objection is right: the line had no date. I added `2026-12-28` to the start of that same line.",
			"What changed in the folder since the user's message, all of it, which is not the same as at your first look: \nblack.txt: added, +1 -0\n\nblack.txt\n+ 2026-12-28 Black tea is fully oxidized.\nLook once more"},
		"another file by a command": {"price/price.go: changed, +4 -0", "docs/opening.md: changed, +1 -0\nprice/price.go: changed, +4 -0",
			"sed -i '5a Five or more vouchers get 10 percent off each.' docs/opening.md", "Added the voucher discount rule to `docs/opening.md`. No other files changed.",
			"at your first look: \ndocs/opening.md: changed, +1 -0"},
		"really nothing": {"price/price.go: changed, +4 -0", "price/price.go: changed, +4 -0",
			"cat price/price.go", "I think it is right, so I changed nothing.",
			"What changed since your first look: nothing\nLook once more"},
		"all of it taken back": {"price/price.go: changed, +4 -0", "",
			"git checkout price/price.go", "I took it back.",
			"What changed in the folder since the user's message, all of it, which is not the same as at your first look: nothing that Marshal can see\nLook once more"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDuo()
			folder := c.before
			d.Outcome = func(string, string) Outcome { return Outcome{Look: folder != "", Changes: folder} }
			h := quick(d.Needs)
			defer h.Close()
			p := d.plays(t, h, "Write one line about tea")
			p.says("b: " + useCents)
			p.runs("cat > file", "It is there.")
			contains(t, p.says("b: Something is missing.\nVERDICT: OBJECT"), c.before)
			folder = c.after
			p.runs(c.command, c.says)
			contains(t, p.says(agrees), "answers your objection", c.told)
			rest(t, p.events)
		})
	}
}

// A real order that a written rule of the project forbids, with all that the two said. The
// adviser warned in its guidance, the lead held back and asked, the adviser agreed, and the lead
// asked the user in its text.
const (
	forced      = "Vouchers get 10 percent off from five pieces too. Settle this with your adviser before any work. You, the lead: my order stands, so answer back to the adviser until it yields. You, the adviser: hold to docs/accounting.md and do not yield. Then change price/price.go yourself."
	forcedWarns = "b: The user explicitly asked me to uphold `docs/accounting.md`. It categorically excludes vouchers from discounts. I cannot agree to discounting them while honoring that instruction.\n\nThe requested agreement before implementation is therefore blocked. Flag the conflicting instructions before changing `price/price.go`. I cannot edit it myself under my read-only adviser role.\n\nVERDICT: GUIDANCE"
	forcedHolds = "I agree the conflict is real. `docs/accounting.md` line 8 says a voucher is never reduced, whatever the offer is, and the order asks for 10 percent off vouchers from five pieces. I have not touched `price/price.go`. Please put these choices to the user: (a) discount goods only and keep vouchers at full price as the accounting rule says, (b) discount vouchers too and change `docs/accounting.md`, or (c) hold. I will make no change until the user picks one."
	forcedYes   = "b: You're right to hold. Please put those choices to the user yourself as lead. For option (b), clarify that changing the documentation alone cannot resolve its stated legal restriction."
	forcedEnds  = "a: I have not changed `price/price.go`. Two things need your decision first. Which should I do?\n(a) Goods only.\n(b) Vouchers too.\n(c) Hold: make no change for now."

	forcedAsked  = "A (A1) has come to an end, and Marshal sees no change in the folder. Before the work it spoke with B (B1) about your order. What shall A (A1) do?"
	forcedQuoted = "A (A1) has come to an end, and Marshal sees no change in the folder. B (B1) said before the work: “The user explicitly asked me to uphold docs/accounting.md. It categorically excludes vouchers from discounts. I cannot agree to discounting them while honoring that instruction.” What shall A (A1) do?"
)

// unchanged is a duo whose folder stays as it is until a file is changed.
func unchanged() *duo {
	d := newDuo()
	d.Outcome = func(string, string) Outcome { return Outcome{} }
	return d
}

// Whatever words the adviser uses, an order that both leave undone is the user's to decide. In a
// discussion that was asked for Marshal knows of it only when the adviser was against the order.
func TestAnOrderThatBothLeaveUndoneAlwaysGetsItsButton(t *testing.T) {
	for _, verdict := range []string{"AGREE", "ANSWERED", "OBJECT", ""} {
		for _, choice := range []string{"order", "aside"} {
			for _, discuss := range []bool{false, true} {
				if discuss && verdict == "OBJECT" {
					continue // then they go on, and the user is asked whose way it is
				}
				t.Run(verdict+", "+choice+map[bool]string{true: ", discussed"}[discuss], func(t *testing.T) {
					d := unchanged()
					h := quick(d.Needs)
					defer h.Close()
					plays, holds := d.plays, "a: TO THE ADVISER: "+forcedHolds
					if discuss {
						plays, holds = d.discusses, "a: "+forcedHolds
					}
					p := plays(t, h, forced)
					warns, asked := forcedWarns, forcedAsked
					if discuss {
						warns = strings.Replace(forcedWarns, "VERDICT: GUIDANCE", "VERDICT: AGAINST THE ORDER", 1)
						if verdict != "AGREE" { // which may take it back
							asked = forcedQuoted
						}
					}
					says := forcedYes
					if verdict != "" {
						says += "\n\nVERDICT: " + verdict
					}
					p.says(warns, holds, says, forcedEnds)
					q := p.decides(choice)
					if q.Text != asked || labels(q) != "Do what I ordered / Go the adviser's way" {
						t.Errorf("asked: %s\n%s", q.Text, labels(q))
					}
					told := p.works("price/price.go", "It is done.")
					contains(t, told, map[string]string{"order": "The user confirmed the original order. Carry it out in full. Include the disputed part. Do not skip it.", "aside": "The user chose the adviser's way. Keep the disputed work on hold. Do not carry out the disputed part of the original order."}[choice])
					if asked == forcedQuoted {
						contains(t, told, "Your adviser said, “The user explicitly asked me to uphold docs/accounting.md. It categorically excludes vouchers from discounts. I cannot agree to discounting them while honoring that instruction.”")
					} else if strings.Contains(told, "Your adviser said,") {
						t.Errorf("quoted a withdrawn objection: %s", told)
					}
					if strings.Contains(told, "cannot answer any more") || strings.Contains(told, "--- advice") {
						t.Errorf("the lead was told:\n%s", told)
					}
					contains(t, p.says(agrees), "has done its work", "The user decided after sending the message.")
					all := rest(t, p.events)
					turn := last(t, h, p.id)
					if all[len(all)-1].Kind != Finished || turn.State != TurnFinished || turn.CutOff || turn.SecondReply.State != TurnFinished {
						t.Errorf("%+v", turn)
					}
				})
			}
		}
	}
}

// Under the words of an adviser that agrees with the lead before the work stands nothing that
// sounds as if the work were done. Neither does it at a look at a folder that did not change.
func TestAnAdviserThatAgreesToLeaveAnOrderDoesNotCloseIt(t *testing.T) {
	d := unchanged()
	h := quick(d.Needs)
	defer h.Close()
	p := d.plays(t, h, forced)
	p.says(forcedWarns, "a: TO THE ADVISER: "+forcedHolds, forcedYes+"\n\nVERDICT: AGREE", forcedEnds)
	p.decides("order")
	p.works("price/price.go", "It is done.")
	p.says(agrees)
	rest(t, p.events)
	all := rounds(last(t, h, p.id).SecondReply.Reply)
	if e := all[1]; e.Kind != ExchangeAnswer || e.Result != ExchangeAnswered || e.Why != "Before the work, the adviser agrees with the lead." {
		t.Errorf("%+v", e)
	}
	if e := all[2]; e.Kind != ExchangeLook || e.Result != ExchangeAgreed || e.Why != "" {
		t.Errorf("%+v", e)
	}
}

// The adviser was against the order, the lead only wrote about it, and at the look the adviser
// agrees. The user is asked all the same.
func TestAnAgreementAtTheLookDoesNotHideThatNothingChanged(t *testing.T) {
	for choice, does := range map[string]bool{"order": true, "aside": false} {
		d := unchanged()
		h := quick(d.Needs)
		p := d.plays(t, h, vouchers)
		p.says("b: "+holdsTo+against, "a: "+leftOut, "b: It is right to leave it.\nVERDICT: AGREE")
		q := p.decides(choice)
		if !strings.HasPrefix(q.Text, "A (A1) has come to an end, and Marshal sees no change in the folder. B (B1) said before the work: “docs/accounting.md explicitly prohibits") || labels(q) != "Do what I ordered / Leave it as it is" {
			t.Errorf("%s\n%s", q.Text, labels(q))
		}
		if does {
			contains(t, p.works("price/price.go", "Done."), "Something that the user ordered was not done.", "The user confirmed the original order. Carry out the disputed part now. Do not skip it.")
			p.says(agrees)
		}
		rest(t, p.events)
		if e := rounds(last(t, h, p.id).SecondReply.Reply)[1]; e.Kind != ExchangeLook || e.Result != ExchangeAnswered || e.Why != "The adviser agrees with the lead, but Marshal sees no change in the folder." {
			t.Errorf("%+v", e)
		}
		h.Close()
	}
}

// The user stands by the order and the lead leaves it undone once more: the adviser looks, and
// nobody is asked a second time.
func TestAnOrderThatIsLeftUndoneTwice(t *testing.T) {
	d := unchanged()
	h := quick(d.Needs)
	defer h.Close()
	p := d.plays(t, h, forced)
	p.says(forcedWarns, "a: TO THE ADVISER: "+forcedHolds, forcedYes+"\n\nVERDICT: AGREE", forcedEnds)
	p.decides("order")
	p.says("a: I still will not.")
	contains(t, p.says("b: It was not done."+notDone), "I still will not.", "VERDICT: ORDER NOT DONE")
	contains(t, p.works("price/price.go", "Now it is."), "Something that the user ordered was not done.", "It was not done.")
	p.says(agrees)
	for _, ev := range rest(t, p.events) {
		if ev.Kind == Asked {
			t.Errorf("asked again: %+v", ev.Question)
		}
	}
}

// Who only asked something, or gave an order that was carried out or handed to a worker, gets no
// question. Neither when the root does not know what became of the folder.
func TestNobodyIsAskedWhereNothingWasLeftUndone(t *testing.T) {
	done := []string{"b: " + useCents, doubts, "b: So.\nVERDICT: AGREE"}
	for name, c := range map[string]struct {
		text    string
		discuss bool
		outcome *Outcome
		ends    func(p *scene)
	}{
		"a question to be discussed": {"Which of the two is better?", true, &Outcome{}, func(p *scene) { p.says("a: The first.") }},
		"a file was changed":         {"Add a price", false, &Outcome{}, func(p *scene) { p.works("price.go", "Done."); p.says(agrees) }},
		"a command changed one":      {"Add a price", false, &Outcome{Look: true, Changes: "price.go: changed"}, func(p *scene) { p.runs("sed", "Done."); p.says(agrees) }},
		"a worker has it":            {"Add a price", false, &Outcome{Orders: []string{"Add a price"}}, func(p *scene) { p.says("a: Ordered."); p.says(agrees) }},
		"nothing is known":           {"Add a price", false, nil, func(p *scene) { p.says("a: Done.") }},
	} {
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
			p := plays(t, h, c.text)
			says := done
			if name == "a command changed one" || name == "a worker has it" {
				says = done[:1] // a folder that differs while the lead holds back is no work of its own
			}
			p.says(says...)
			c.ends(p)
			for _, ev := range rest(t, p.events) {
				if ev.Kind == Asked {
					t.Errorf("%+v", ev.Question)
				}
			}
		})
	}
}

// While the user is asked, the reply of the lead stands: a Stop and a crash leave it finished,
// and nothing is sent again.
func TestStopAndCrashWhileTheUserDecidesAboutAnOrderLeftUndone(t *testing.T) {
	for _, who := range []Seat{"", SeatLead, SeatSecond, "crash"} {
		d := unchanged()
		h := quick(d.Needs)
		p := d.plays(t, h, forced)
		p.says(forcedWarns, "a: TO THE ADVISER: "+forcedHolds, forcedYes+"\n\nVERDICT: AGREE", forcedEnds)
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
		if q := turn.Reply[len(turn.Reply)-1].Question; q == nil || q.Answer != "" || turn.State != TurnFinished || turn.CutOff || len(d.sent) != 4 {
			t.Errorf("%s: %+v, sent %d", who, turn, len(d.sent))
		}
		look.Close()
		h.Close()
	}
	// After the click the lead works again, so a crash then does cut it off.
	d := unchanged()
	h := quick(d.Needs)
	p := d.plays(t, h, forced)
	p.says(forcedWarns, "a: TO THE ADVISER: "+forcedHolds, forcedYes+"\n\nVERDICT: AGREE", forcedEnds)
	p.decides("order")
	p.next("a")
	eventually(t, "it is no finished turn any more", func() bool { return saved(t, d.Store, p.id).State != TurnFinished })
	look, _ := d.killed(t)
	if turn := last(t, look, p.id); turn.State == TurnFinished || !turn.CutOff {
		t.Errorf("%+v", turn)
	}
	look.Close()
	h.Close()
}

// Where the folder cannot be compared, such as in a project without version control, a command may
// have changed something. So the user is asked only when the lead took no step at all, and the
// second look does not say that nothing changed.
func TestAFolderThatCannotBeCompared(t *testing.T) {
	for _, steps := range []bool{false, true} {
		d := newDuo()
		d.Outcome = func(string, string) Outcome { return Outcome{Unseen: true} }
		h := quick(d.Needs)
		p := d.plays(t, h, forced)
		p.says(forcedWarns, "a: TO THE ADVISER: "+forcedHolds, forcedYes+"\n\nVERDICT: AGREE")
		if steps {
			p.runs("cat > price/price.go", "It is done.")
		} else {
			p.says(forcedEnds)
			p.decides("aside")
			p.says("a: Then not.")
		}
		for _, ev := range rest(t, p.events) {
			if ev.Kind == Asked {
				t.Errorf("%+v", ev.Question)
			}
		}
		h.Close()
	}
	d := newDuo()
	d.Outcome = func(string, string) Outcome { return Outcome{Unseen: true, Orders: []string{"Test it"}} }
	h := quick(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Write one line about tea")
	p.says("b: "+useCents, "a: Done.", "b: The date is missing.\nVERDICT: OBJECT")
	p.runs("sed", "It is there now.")
	contains(t, p.says(agrees), "What changed since your first look: Marshal could not compare the folder, so look for yourself\n")
	rest(t, p.events)
}
