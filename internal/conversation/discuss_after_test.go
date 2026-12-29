package conversation

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// works lets the lead change a file and say something then.
func (p *scene) works(file, text string) (told string) {
	p.Helper()
	told, s := p.next("a")
	s.changes(file)
	s.reply(text)
	return told
}

func (s *seat) changes(file string) {
	s.says <- Event{Kind: ActivityStep, Activity: Activity{ID: "change " + file, Title: "Change " + file, State: ActivityStarted}}
	s.says <- Event{Kind: ActivityStep, Activity: Activity{ID: "change " + file, State: ActivityDone, Change: "+ in " + file}}
}

const (
	faulty = "b: price.go rounds twice.\nVERDICT: OBJECT"
	agrees = "b: I read price.go.\nVERDICT: AGREE"
)

func TestTheAdviserLooksAtWhatWasDone(t *testing.T) {
	d := newDuo()
	var asked []string
	d.Outcome = func(conversation, turn string) Outcome {
		asked = append(asked, conversation+" "+turn)
		return Outcome{Look: true, Changes: "price.go\n+ cents", Orders: []string{"Test it: write a test"}}
	}
	h := connected(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Add a price")
	p.says("b: " + nothingToAdd)
	_, lead := p.next("a")
	lead.says <- Event{Kind: TextPiece, Text: "Let me see."}
	lead.changes("price.go")
	lead.reply("It is there.")
	text := p.says(faulty)
	contains(t, text, "A (A1) has done its work", "The user's message: Add a price", "What A (A1) says: \nIt is there.\nIts steps:",
		"Change price.go: done", "price.go\n+ cents", "What the user added while it worked: nothing", "Test it: write a test\nThat work goes on", "VERDICT: OBJECT")
	if strings.Contains(text, "Let me see.") {
		t.Errorf("the adviser was told:\n%s", text)
	}
	text = p.works("round.go", "It rounds once now.")
	contains(t, text, "Your adviser has looked at your work and objects:\n--- advice ---\nprice.go rounds twice.\n--- end of the advice ---", "Repair what is right")
	if strings.Contains(text, "Add a price") {
		t.Errorf("the lead was told:\n%s", text)
	}
	text = p.says("b: Still twice.\nVERDICT: OBJECT")
	contains(t, text, "answers your objection:\n--- A (A1) ---\nIt rounds once now.\n--- end ---", "What changed since your first look: \nChange round.go\n+ in round.go")
	if strings.Contains(text, "price.go") {
		t.Errorf("told again what it has seen:\n%s", text)
	}
	all := rest(t, p.events)
	if end := all[len(all)-1]; end.Kind != Finished || end.Stopped || len(d.sent) != 5 || !slices.Equal(asked, []string{p.id + " " + p.turn, p.id + " " + p.turn}) {
		t.Errorf("%+v, asked %q", end, asked)
	}
	turn := last(t, h, p.id)
	if a, b := exchanges(turn.Reply), exchanges(turn.SecondReply.Reply); a != "2 to-adviser went-on to=second, 4 repair went-on to=second" || b != "1 guidance nothing-to-add to=, 3 look objected to=lead, 5 second-look objected to=" {
		t.Errorf("%s\n%s", a, b)
	}

	// The lead acts on what is still open, and on nothing it has heard before.
	p.events = h.Take(t.Context(), Message{Conversation: p.id, Who: SeatLead, Text: "Act on this advice of B (B1):\n\nStill twice."})
	if text = p.says("a: Done."); strings.Count(text, "Still twice.") != 1 || strings.Contains(text, "price.go rounds twice.") {
		t.Errorf("the lead was told:\n%s", text)
	}
	rest(t, p.events)
}

// What makes a look, and what does not.
func TestWhenTheAdviserLooks(t *testing.T) {
	for _, c := range []struct {
		name    string
		outcome *Outcome
		lead    func(*scene)
		look    string // "" for none
	}{
		{"a question", &Outcome{}, func(p *scene) { p.says("a: 5 cents.") }, ""},
		{"nothing is known", nil, func(p *scene) { p.says("a: 5 cents.") }, ""},
		{"a change, and the root knows nothing", nil, func(p *scene) { p.works("price.go", "Done.") }, "+ in price.go"},
		{"the folder changed", &Outcome{Look: true, Changes: "made by a command"}, func(p *scene) { p.says("a: Done.") }, "made by a command"},
		{"only orders", &Outcome{Orders: []string{"Test it"}}, func(p *scene) { p.says("a: Ordered.") }, "Test it"},
		{"a refused change", &Outcome{}, func(p *scene) {
			_, s := p.next("a")
			s.says <- Event{Kind: ActivityStep, Activity: Activity{ID: "1", Title: "Change price.go", State: ActivityFailed, Change: "+ 1"}}
			s.reply("I may not.")
		}, ""},
		{"it asks and has changed something already", &Outcome{}, func(p *scene) { p.works("price.go", "TO THE ADVISER:\nWhy cents?") }, "Why cents?"},
		{"it asks, and only the user changed something", &Outcome{Look: true}, func(p *scene) {
			p.says(doubts, "b: So.\nVERDICT: ANSWERED")
			p.says("a: Done.")
		}, "nothing"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDuo()
			if c.outcome != nil {
				d.Outcome = func(string, string) Outcome { return *c.outcome }
			}
			h := connected(d.Needs)
			defer h.Close()
			p := d.plays(t, h, "Add a price")
			p.says("b: " + useCents)
			c.lead(p)
			if c.look != "" {
				contains(t, p.says(agrees), "has done its work", c.look)
			}
			rest(t, p.events)
			turn := last(t, h, p.id)
			if looked := strings.Contains(exchanges(turn.SecondReply.Reply), " look agreed to="); looked != (c.look != "") || turn.State != TurnFinished || turn.SecondReply.State != TurnFinished {
				t.Errorf("looked: %v, %+v", looked, turn)
			}
		})
	}
}

// Only an objection that is whole sends the lead back to work.
func TestALookWithoutAnObjection(t *testing.T) {
	for name, c := range map[string]struct {
		looks func(*seat)
		want  string
	}{
		"no verdict": {func(s *seat) { s.reply("Fine, I think.") }, "3 look no-verdict to="},
		"fails":      {func(s *seat) { s.says <- Event{Kind: Failed, Text: "It broke."} }, "3 look not-reached to="},
		"too long":   {func(s *seat) { s.says <- Event{Kind: TextPiece, Text: "It rounds twice. And"} }, "3 look stopped to="},
	} {
		d := newDuo()
		h := connected(d.Needs)
		h.within.look = 50 * time.Millisecond
		p := d.plays(t, h, "Add a price")
		p.says("b: " + useCents)
		p.works("price.go", "Done.")
		_, s := p.next("b")
		c.looks(s)
		all := rest(t, p.events)
		turn := last(t, h, p.id)
		if got := exchanges(turn.SecondReply.Reply); !strings.HasSuffix(got, c.want) || all[len(all)-1].Kind != Finished || turn.State != TurnFinished || turn.Failure != "" {
			t.Errorf("%s: %s %+v", name, got, turn)
		}
		h.Close()
	}
}

// The rows of the look and the repair, in the same columns as before the work.
func TestStopAndCrashAfterTheWork(t *testing.T) {
	for _, at := range []struct {
		name  string
		plays func(*scene) *seat
		looks bool // the adviser speaks, and the work is over
		saved string
	}{
		{"the look", func(p *scene) *seat { _, s := p.next("b"); return s }, true, "1 guidance guidance-given to=lead, 3 look stopped to="},
		{"the repair", func(p *scene) *seat { p.says(faulty); _, s := p.next("a"); return s }, false, "2 to-adviser went-on to=second, 4 repair stopped to="},
		{"the second look", func(p *scene) *seat { p.says(faulty, "a: Done."); _, s := p.next("b"); return s }, true, "1 guidance guidance-given to=lead, 3 look objected to=lead, 5 second-look stopped to="},
	} {
		reaches := func(t *testing.T) (*scene, *seat) {
			d := newDuo()
			h := quick(d.Needs)
			p := d.plays(t, h, "Add a price")
			p.says("b: " + useCents)
			p.works("price.go", "Done.")
			s := at.plays(p)
			s.says <- Event{Kind: TextPiece, Text: "Half"}
			eventually(t, "it is saved", func() bool {
				turn := saved(t, d.Store, p.id)
				return strings.HasSuffix(spoken(turn.Reply), "Half") || strings.HasSuffix(spoken(turn.SecondReply.Reply), "Half")
			})
			_, err := h.Queue(Message{Conversation: p.id, Text: "later"})
			must(t, err)
			return p, s
		}
		stands := func(t *testing.T, turn Turn) {
			t.Helper()
			parts := turn.Reply
			if at.looks {
				parts = turn.SecondReply.Reply
			}
			if got := exchanges(parts); got != at.saved || !strings.HasSuffix(spoken(parts), "Half") || !strings.Contains(spoken(turn.Reply), "Done.") {
				t.Errorf("saved: %s %q %q", got, spoken(turn.Reply), spoken(turn.SecondReply.Reply))
			}
		}
		for _, who := range []Seat{"", SeatLead} {
			t.Run(at.name+", Stop of "+string(who), func(t *testing.T) {
				p, _ := reaches(t)
				defer p.h.Close()
				sent := len(p.d.sent)
				if !p.h.StopOneTurn(p.id, p.turn, who) {
					t.Fatal("no Stop")
				}
				all := rest(t, p.events)
				turn := last(t, p.h, p.id)
				stands(t, turn)
				if end := all[len(all)-1]; end.Kind != Finished || end.Stopped == at.looks || (turn.State == TurnFinished) != at.looks || turn.CutOff || turn.EndedByMarshal || turn.SecondReply.State != TurnStopped || turn.SecondReply.CutOff {
					t.Errorf("%+v %+v %+v", end, turn, turn.SecondReply)
				}
				if texts(t, p.h, p.id) != "later*" || len(p.d.sent) != sent {
					t.Errorf("waiting: %s, sent %q", texts(t, p.h, p.id), p.d.sent)
				}
			})
		}
		t.Run(at.name+", Stop of the adviser", func(t *testing.T) {
			p, speaks := reaches(t)
			defer p.h.Close()
			if !p.h.StopOneTurn(p.id, p.turn, SeatSecond) {
				t.Fatal("no Stop")
			}
			if !at.looks {
				speaks.reply("")
			}
			rest(t, p.events)
			p.says("b: "+nothingToAdd, "a: Later.") // what waited goes on, and there is no other look
			eventually(t, "what waited is answered", func() bool { turn := last(t, p.h, p.id); return turn.Text == "later" && turn.State == TurnFinished })
			c, err := p.h.Open(p.id)
			must(t, err)
			if turn := c.Turns[0]; turn.State != TurnFinished || turn.SecondReply.State != TurnStopped || turn.SecondReply.EndedByMarshal {
				t.Errorf("%+v %+v", turn, turn.SecondReply)
			}
		})
		t.Run(at.name+", crash", func(t *testing.T) {
			p, _ := reaches(t)
			h, d := p.d.killed(t)
			defer p.h.Close()
			defer h.Close()
			turn := last(t, h, p.id)
			stands(t, turn)
			if at.looks {
				if turn.State != TurnFinished || turn.CutOff || turn.EndedByMarshal || turn.SecondReply.State != TurnStopped || !turn.SecondReply.EndedByMarshal || turn.SecondReply.CutOff || turn.Facts.Duration == 0 {
					t.Errorf("%+v %+v", turn, turn.SecondReply)
				}
				if cuts, err := h.CutOffs(); err != nil || len(cuts) != 0 || h.SendAgain(p.id, p.turn) == nil {
					t.Errorf("it is offered again: %+v %v", cuts, err)
				}
				return
			}
			if turn.State != TurnStopped || !turn.CutOff {
				t.Errorf("%+v", turn)
			}
			must(t, h.SendAgain(p.id, p.turn))
			contains(t, d.speaks(t, "second b", 1, nothingToAdd), "Before A (A1) begins")
			d.speaks(t, "lead a", 1, "Done.")
		})
		t.Run(at.name+", closed", func(t *testing.T) {
			p, _ := reaches(t)
			p.h.Close()
			rest(t, p.events)
			h := connected(p.d.Needs)
			defer h.Close()
			turn := last(t, h, p.id)
			stands(t, turn)
			if (turn.State == TurnFinished) != at.looks || turn.CutOff == at.looks || turn.SecondReply.State != TurnStopped || !turn.SecondReply.EndedByMarshal || texts(t, h, p.id) != "later*" {
				t.Errorf("%+v %+v %s", turn, turn.SecondReply, texts(t, h, p.id))
			}
		})
	}
}

// Every exchange is reported once, before its words go to the other one.
func TestEveryExchangeIsReported(t *testing.T) {
	d := newDuo()
	var got []Exchange
	sent := map[int]int{}
	d.Advised = func(e Exchange) error {
		d.mu.Lock()
		defer d.mu.Unlock()
		got = append(got, e)
		sent[e.Number] = len(d.sent)
		return nil
	}
	h := connected(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Add a price")
	p.says("b: "+useCents, doubts, "b: So.\nVERDICT: ANSWERED")
	p.works("price.go", "Done.")
	p.says(faulty, "a: Repaired.", agrees)
	rest(t, p.events)
	want := []string{"guidance second lead Use cents, see price.go.", "to-adviser lead second Why cents?", "answer second lead So.", "to-adviser lead second Done.",
		"look second lead price.go rounds twice.", "repair lead second Repaired.", "second-look second  I read price.go."}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i, e := range got {
		if line := strings.Join([]string{string(e.Kind), string(e.From), string(e.To), e.Text}, " "); line != want[i] || e.Number != i+1 || e.Conversation != p.id || e.Turn != p.turn || e.Result == "" || e.At.IsZero() || sent[e.Number] != i+1 {
			t.Errorf("%d: %q %+v, after %d messages", i, line, e, sent[e.Number])
		}
	}

	// The adviser alone, and one that is stopped.
	p.events = h.Take(t.Context(), Message{Conversation: p.id, Who: SeatSecond, Text: "And you?"})
	p.says("b: I agree.")
	rest(t, p.events)
	if e := got[len(got)-1]; len(got) != 8 || e.Number != 1 || e.Kind != ExchangeDirect || e.From != SeatSecond || e.To != "" || e.Text != "I agree." || e.Result != ExchangeNoVerdict || heard(last(t, h, p.id).SecondReply.Reply) {
		t.Errorf("%+v", got)
	}
	p.events = h.Take(t.Context(), Message{Conversation: p.id, Text: "Stop"})
	now := until(t, p.events, VoiceStarted)[0]
	p.next("b")
	h.StopTurn(p.id, now.Turn)
	rest(t, p.events)
	if e := got[len(got)-1]; len(got) != 9 || e.Result != ExchangeStopped || e.Kind != ExchangeGuidance {
		t.Errorf("%+v", got)
	}
}

// What was not reported is not passed on, not now and not with a later message.
func TestWhatIsNotReportedIsNotPassedOn(t *testing.T) {
	for number, c := range map[int]struct {
		plays func(*scene)
		says  string // the words that nobody else may hear
	}{
		1: {func(p *scene) {
			if text := p.says("a: Yes."); strings.Contains(text, "advice") {
				p.Errorf("told:\n%s", text)
			}
		}, "Use cents"},
		2: {func(p *scene) { contains(p.T, p.says(doubts, "a: Yes."), "cannot answer any more") }, "Why cents?"},
		3: {func(p *scene) { contains(p.T, p.says(doubts, objects, "a: Yes."), "cannot answer any more") }, "rounding"},
		4: {func(p *scene) {
			p.says(doubts, "b: So.\nVERDICT: ANSWERED")
			p.works("price.go", "I am done.")
		}, "I am done."},
		5: {func(p *scene) {
			p.says(doubts, "b: So.\nVERDICT: ANSWERED")
			p.works("price.go", "Yes.")
			p.says(faulty)
		}, "rounds twice"},
	} {
		d := newDuo()
		var mu sync.Mutex
		d.Advised = func(e Exchange) error {
			mu.Lock()
			defer mu.Unlock()
			if e.Number == number && e.Kind != ExchangeDirect {
				return errors.New("The journal is full.")
			}
			return nil
		}
		h := connected(d.Needs)
		p := d.plays(t, h, "Add a price")
		p.says("b: " + useCents)
		c.plays(p)
		rest(t, p.events)
		turn := last(t, h, p.id)
		parts := slices.Concat(turn.Reply, turn.SecondReply.Reply)
		if n := slices.IndexFunc(parts, func(p Part) bool { return p.Exchange != nil && p.Exchange.Number == number }); !parts[n].Exchange.Refused || parts[n].Exchange.To != "" || parts[n].Exchange.Why != "The journal is full." || turn.State != TurnFinished {
			t.Errorf("%d: %+v %+v", number, parts[n].Exchange, turn)
		}
		for _, restart := range []bool{false, true} {
			if restart { // both are told anew what was said
				h.Close()
				d.Engine.Resumed = func(Session) bool { return false }
				h = connected(d.Needs)
			}
			p.events = h.Take(t.Context(), Message{Conversation: p.id, Text: "Go on"})
			for _, line := range []string{"b: " + nothingToAdd, "a: Yes."} {
				if text := p.says(line); strings.Contains(text, c.says) {
					t.Errorf("%d, restart %v: passed on later:\n%s", number, restart, text)
				}
			}
			rest(t, p.events)
		}
		h.Close()
	}
}

func TestADirectAnswerThatIsNotReported(t *testing.T) {
	d := newDuo()
	d.Advised = func(Exchange) error { return errors.New("The journal is full.") }
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(t.Context(), Message{Text: "And you?", Engine: "a", Model: "a1", Who: SeatSecond, Second: &Voice{Engine: "b", Model: "b1"}})
	d.speaks(t, "second b", 1, "Use cents.")
	id := rest(t, events)[0].Conversation
	if e := last(t, h, id).SecondReply.Reply[0].Exchange; e == nil || !e.Refused || e.Why != "The journal is full." || e.Kind != ExchangeDirect {
		t.Fatalf("%+v", e)
	}
	all := rest(t, h.Take(t.Context(), Message{Conversation: id, Who: SeatLead, Text: "Act on this advice of B (B1):\n\nUse cents."}))
	if end := all[len(all)-1]; end.Kind != Failed || end.Text != "The adviser's words cannot go to the lead. The journal is full." || len(d.sent) != 1 {
		t.Fatalf("%+v %q", end, d.sent)
	}
	events = h.Take(t.Context(), Message{Conversation: id, Who: SeatLead, Text: "Go"})
	text := d.speaks(t, "lead a", 1, "Yes.")
	rest(t, events)
	if contains(t, text, "And you?"); strings.Contains(text, "Use cents.") {
		t.Fatalf("passed on:\n%s", text)
	}
	events = h.Take(t.Context(), Message{Conversation: id, Who: SeatLead, Text: "Use cents."}) // the user's own words
	contains(t, d.speaks(t, "lead a", 2, "Yes."), "Use cents.")
	rest(t, events)
}

// Some messages go to the lead alone, and the user is told why.
func TestAMessageWithoutTheAdviser(t *testing.T) {
	d := newDuo()
	asked := 0
	d.Alone = func(m Message) bool { asked++; return m.Text == "Plan the tree" }
	h := d.taught()
	defer h.Close()
	p := d.plays(t, h, "Plan the tree")
	if text := p.says("a: Here."); strings.Contains(text, "advise") {
		t.Errorf("told:\n%s", text)
	}
	rest(t, p.events)
	turn := last(t, h, p.id)
	if turn.Who != SeatLead || turn.SecondReply != nil || turn.Second == nil || !slices.Contains(turn.Notes, "The adviser is not asked for this plan.") || len(d.sent) != 1 {
		t.Fatalf("%+v", turn)
	}
	p.events = h.Take(t.Context(), Message{Conversation: p.id, Text: "Go on"})
	p.says("b: "+nothingToAdd, "a: Yes.")
	rest(t, p.events)
	if asked != 2 || exchanges(last(t, h, p.id).Reply) == "" {
		t.Errorf("asked %d times", asked)
	}
}

// The lead cannot begin, so its adviser is not asked and says that it did not speak.
func TestNobodyIsAskedWithoutAMode(t *testing.T) {
	d := newDuo()
	d.StartMode = func(string) (string, error) { return "", errors.New("No mode.") }
	h := connected(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "one")
	all := rest(t, p.events)
	turn := last(t, h, p.id)
	if end := endOf(all, SeatSecond); all[len(all)-1].Kind != Failed || !end.Stopped || turn.SecondReply.State != TurnStopped || turn.SecondReply.CutOff || turn.discussed() || len(d.sent) != 0 {
		t.Errorf("%+v %+v", end, turn.SecondReply)
	}
}

// The window's button sends the words of the adviser as a message to the lead. What was refused
// does not go to it by that way either, at once, as a waiting message or after a restart.
func TestActingOnWhatWasRefused(t *testing.T) {
	for _, c := range []struct {
		name  string
		kind  ExchangeKind
		plays func(*scene)
		says  string
	}{
		{"the look", ExchangeLook, func(p *scene) { p.says(faulty) }, "price.go rounds twice."},
		{"the second look", ExchangeSecondLook, func(p *scene) {
			p.says(faulty, "a: Repaired.", "b: Still twice.\nVERDICT: OBJECT")
		}, "Still twice."},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDuo()
			d.Advised = func(e Exchange) error {
				if e.Kind == c.kind {
					return errors.New("The journal is full.")
				}
				return nil
			}
			h := connected(d.Needs)
			p := d.plays(t, h, "Add a price")
			p.says("b: " + useCents)
			p.works("price.go", "Done.")
			c.plays(p)
			rest(t, p.events)
			act := Message{Conversation: p.id, Who: SeatLead, Text: "Act on this advice of B (B1):\n\n" + c.says}
			d.mu.Lock()
			sent := len(d.sent)
			d.mu.Unlock()
			for _, restart := range []bool{false, true} {
				if restart {
					h.Close()
					h = connected(d.Needs)
				}
				if _, err := h.Queue(act); err == nil || !strings.Contains(err.Error(), "The journal is full.") {
					t.Errorf("restart %v, waiting: %v", restart, err)
				}
				short, end := context.WithTimeout(t.Context(), 2*time.Second)
				all := rest(t, h.Take(short, act))
				end()
				if last := all[len(all)-1]; last.Kind != Failed || !strings.Contains(last.Text, "The journal is full.") {
					t.Errorf("restart %v: %+v", restart, last)
				}
				d.mu.Lock()
				if len(d.sent) != sent {
					t.Errorf("restart %v: passed on: %q", restart, d.sent[sent:])
				}
				d.mu.Unlock()
			}
			h.Close()
		})
	}
}

// In a look the adviser is held as in its guidance: it is told no, and one that writes all the
// same is stopped and the lead is not told what it said.
func TestTheAdviserWritesNothingInALook(t *testing.T) {
	for _, second := range []bool{false, true} {
		for _, disobeys := range []bool{false, true} {
			d := newDuo()
			h := connected(d.Needs)
			p := d.plays(t, h, "Add a price")
			p.says("b: " + useCents)
			p.works("price.go", "Done.")
			if second {
				p.says(faulty)
				p.works("round.go", "Repaired.")
			}
			text, adviser := p.next("b")
			if !strings.HasPrefix(text, "second b in plan: ") {
				t.Errorf("second look %v: told in another mode:\n%s", second, text)
			}
			if disobeys {
				adviser.says <- Event{Kind: TextPiece, Text: "I did it myself."}
				adviser.changes("mine.go")
			} else {
				adviser.says <- Event{Kind: ActivityStep, Activity: Activity{ID: "w", Title: "Write mine.go", State: ActivityStarted}}
				adviser.says <- Event{Kind: Asked, Question: Question{ID: "q", Text: "May I write mine.go?", Choices: []Choice{{ID: "y"}, {ID: "n", No: true}}}}
				eventually(t, "the adviser is told no", func() bool { // an engine waits for it with its step
					d.mu.Lock()
					defer d.mu.Unlock()
					return len(d.answers) > 0
				})
				adviser.says <- Event{Kind: ActivityStep, Activity: Activity{ID: "w", State: ActivityFailed}}
				adviser.reply("I read it.\nVERDICT: AGREE")
			}
			all := rest(t, p.events)
			turn := last(t, h, p.id)
			sr := turn.SecondReply
			d.mu.Lock()
			answers, sent := slices.Clone(d.answers), strings.Join(d.sent, "\n")
			d.mu.Unlock()
			if turn.State != TurnFinished || all[len(all)-1].Kind != Finished {
				t.Errorf("second look %v, disobeys %v: %+v", second, disobeys, turn)
			}
			if disobeys {
				if sr.State != TurnFailed || strings.Contains(sent, "I did it myself.") {
					t.Errorf("second look %v: %+v", second, sr)
				}
			} else {
				step := sr.Reply[len(sr.Reply)-2].Activity
				if !slices.Equal(answers, []string{"second b q=n"}) || step == nil || !step.Declined || sr.State != TurnFinished {
					t.Errorf("second look %v: %v %+v %+v", second, answers, step, sr)
				}
			}
			h.Close()
		}
	}
}
