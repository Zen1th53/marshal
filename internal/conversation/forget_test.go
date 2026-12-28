package conversation

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// forgets lets the played project forget a memory as the real one does it: the permission gets
// another name, and nothing that was said before that moment goes to an engine any more.
func (d *duo) forgets() (forget func()) {
	revision, at := "none", time.Time{}
	d.ReplayFor = func(string) Replay {
		d.mu.Lock()
		defer d.mu.Unlock()
		before := at
		return Replay{Revision: revision, AllowText: func(string) bool { return true }, Allow: func(_ []string, oldest time.Time, _ ...string) bool {
			return before.IsZero() || oldest.After(before)
		}}
	}
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		revision, at = revision+" forgot", time.Now()
	}
}

// The order of the walk in which a memory was forgotten while the lead wrote the file. Nobody
// looked at it, and nothing said so.
func TestAForgetWhileTheLeadWorks(t *testing.T) {
	const why = forgotMeanwhile
	for _, c := range []struct {
		name  string
		plays func(p *scene, forget func())
		want  string
	}{
		{"at work", func(p *scene, forget func()) {
			_, lead := p.next("a")
			lead.changes("docs/packer.md")
			forget()
			lead.reply("I wrote docs/packer.md with four sentences.")
		}, "1 guidance guidance-given to=lead, 3 look not-reached to="},
		{"at the repair", func(p *scene, forget func()) {
			p.works("docs/packer.md", "I wrote docs/packer.md.")
			p.says("b: It has five sentences.\nVERDICT: OBJECT")
			_, lead := p.next("a")
			lead.changes("docs/packer.md")
			forget()
			lead.reply("It has four now.")
		}, "1 guidance guidance-given to=lead, 3 look objected to=lead, 5 second-look not-reached to="},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDuo()
			forget := d.forgets()
			var reported []string
			d.Advised = func(e Exchange) error { reported = append(reported, string(e.Kind)+" "+string(e.Result)); return nil }
			h := connected(d.Needs)
			p := d.plays(t, h, "Write docs/packer.md: four sentences for a new packer about the warehouse, with the entry code. Do it yourself.")
			p.says("b: Use docs/warehouse.md as the source for docs/packer.md.\nVERDICT: GUIDANCE")
			c.plays(p, forget)
			all := rest(t, p.events)
			for _, restart := range []bool{false, true} {
				if restart {
					h.Close()
					h = connected(d.Needs)
				}
				turn := last(t, h, p.id)
				parts := turn.SecondReply.Reply
				if got := exchanges(parts); got != c.want || parts[len(parts)-1].Exchange.Why != why {
					t.Fatalf("restart %v: %s %+v", restart, got, parts[len(parts)-1].Exchange)
				}
				// The work stands, and the adviser has done nothing wrong.
				if turn.State != TurnFinished || turn.CutOff || turn.SecondReply.State != TurnFinished || turn.SecondReply.Failure != "" {
					t.Errorf("restart %v: %+v %+v", restart, turn, turn.SecondReply)
				}
			}
			h.Close()
			told := 0
			for _, ev := range all {
				if ev.Kind == Exchanged && ev.Voice == SeatSecond && ev.Exchange.Result == ExchangeNotReached && ev.Exchange.Why == why {
					told++
				}
			}
			if end := reported[len(reported)-1]; told != 1 || !strings.HasSuffix(end, "look not-reached") || strings.Count(strings.Join(reported, ","), "not-reached") != 1 {
				t.Errorf("told %d times, reported %q", told, reported)
			}
		})
	}
}

// The permission can change although the words themselves may still be told. Then it is the sending
// that is held back.
func TestAForgetOfSomethingElseWhileTheLeadWorks(t *testing.T) {
	d := newDuo()
	revision := "before"
	d.ReplayFor = func(string) Replay {
		d.mu.Lock()
		defer d.mu.Unlock()
		p := allowHistory("")
		p.Revision = revision
		return p
	}
	h := connected(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Add a price")
	p.says("b: " + useCents)
	_, lead := p.next("a")
	lead.changes("price.go")
	d.mu.Lock()
	revision = "after"
	d.mu.Unlock()
	lead.reply("Done.")
	rest(t, p.events)
	turn := last(t, h, p.id)
	parts := turn.SecondReply.Reply
	if got := exchanges(parts); got != "1 guidance guidance-given to=lead, 3 look not-reached to=" || parts[len(parts)-1].Exchange.Why != forgotMeanwhile || turn.SecondReply.State != TurnFinished || len(d.sent) != 2 {
		t.Fatalf("%s %+v %+v", got, parts[len(parts)-1].Exchange, turn.SecondReply)
	}
}

// The same line stands where the journal did not take the lead's words, with its reason.
func TestALookThatTheJournalPrevents(t *testing.T) {
	d := newDuo()
	d.Advised = func(e Exchange) error {
		if e.Kind == ExchangeToAdviser {
			return errors.New("The journal is full.")
		}
		return nil
	}
	h := connected(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Add a price")
	p.says("b: " + useCents)
	p.works("price.go", "Done.")
	rest(t, p.events)
	parts := last(t, h, p.id).SecondReply.Reply
	if got := exchanges(parts); got != "1 guidance guidance-given to=lead, 3 look not-reached to=" || parts[len(parts)-1].Exchange.Why != "The journal is full." {
		t.Fatalf("%s %+v", got, parts[len(parts)-1].Exchange)
	}
}

// The order of the walk in which a memory was forgotten while the adviser gave its guidance. The
// lead was never asked, and a window said that it fell silent and the other one answered.
func TestAForgetInTheGuidance(t *testing.T) {
	d := newDuo()
	forget := d.forgets()
	h := connected(d.Needs)
	p := d.plays(t, h, "Create poem.txt: two lines about a warehouse at night. No numbers and no codes in it. Do it yourself.")
	_, adviser := p.next("b")
	forget()
	adviser.reply(nothingToAdd)
	all := rest(t, p.events)
	if len(d.sent) != 1 {
		t.Fatalf("sent %q", d.sent)
	}
	if lead, end := endOf(all, SeatLead), all[len(all)-1]; !lead.Held || !end.Held || end.Kind != Failed || end.Text != withheld || endOf(all, SeatSecond).Held {
		t.Errorf("%+v %+v", lead, end)
	}
	for _, restart := range []bool{false, true} {
		if restart {
			h.Close()
			h = connected(d.Needs)
		}
		if turn := last(t, h, p.id); !turn.Held || turn.State != TurnFailed || turn.Failure != withheld || turn.SecondReply.Held || turn.SecondReply.State != TurnFinished {
			t.Errorf("restart %v: %+v %+v", restart, turn, turn.SecondReply)
		}
	}
	h.Close()
}

// The adviser alone is held back in the same way when the forgotten words are in what is sent again.
func TestAMessageThatIsHeldBackSaysSo(t *testing.T) {
	d := newDuo()
	forget := d.forgets()
	h := connected(d.Needs)
	p := d.plays(t, h, "The code is 5312")
	p.next("b")
	h.Close()
	rest(t, p.events)
	forget()
	h = connected(d.Needs)
	defer h.Close()
	must(t, h.SendAgain(p.id, p.turn))
	eventually(t, "it is over", func() bool { turn := last(t, h, p.id); return turn.ID != p.turn && turn.State == TurnFailed })
	if turn := last(t, h, p.id); !turn.Held || !turn.SecondReply.Held || len(d.sent) != 1 {
		t.Errorf("%+v %+v", turn, turn.SecondReply)
	}
}

// What the engine itself says about why it does not answer is told as that, and not as held back.
func TestAnAdviserThatCannotAnswerSaysWhy(t *testing.T) {
	for name, says := range map[string]Event{
		"signed out": {Kind: Failed, Text: "Codex is not signed in on this computer.", SignIn: &SignIn{Engine: "b"}},
		"at a limit": {Kind: Failed, Text: "The usage limit is reached.", Limit: &Limit{Until: time.Now().Add(time.Hour)}},
	} {
		d := newDuo()
		h := connected(d.Needs)
		p := d.plays(t, h, "Create seven.txt with the word seven. Do it yourself.")
		_, adviser := p.next("b")
		adviser.says <- says
		p.says("a: I created seven.txt.")
		end := endOf(rest(t, p.events), SeatSecond)
		r := last(t, h, p.id).SecondReply
		if e := r.Reply[0].Exchange; e.Result != ExchangeNotReached || e.Why != says.Text || r.Held || end.Held ||
			(end.SignIn != nil) != (says.SignIn != nil) || end.Limited != (says.Limit != nil) || (r.SignIn != nil) != (says.SignIn != nil) || r.Limited != end.Limited {
			t.Errorf("%s: %+v %+v %+v", name, e, r, end)
		}
		h.Close()
	}
}
