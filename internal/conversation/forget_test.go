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
	const why = "A memory was forgotten meanwhile, so the result was not shown to the adviser."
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
