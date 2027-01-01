package conversation

import (
	"context"
	"strings"
	"testing"
	"time"
)

// scene is a discussion that a test plays: "a" leads and "b" advises.
type scene struct {
	*testing.T
	d      *duo
	h      *Head
	events <-chan Event
	id     string
	turn   string
	count  map[string]int // messages that each has got
}

func (d *duo) plays(t *testing.T, h *Head, text string) *scene {
	t.Helper()
	p := &scene{T: t, d: d, h: h, count: map[string]int{}}
	p.events = h.Take(context.Background(), Message{Text: text, Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}})
	first := until(t, p.events, VoiceStarted)[0]
	p.id, p.turn = first.Conversation, first.Turn
	return p
}

var places = map[string]string{"a": "lead a", "b": "second b"}

// next waits for the next message to one of the two and returns it.
func (p *scene) next(who string) (string, *seat) {
	p.Helper()
	p.count[who]++
	return p.d.got(p.T, places[who], p.count[who])
}

// says lets them reply one after the other, each line as "a: what it says", and returns the
// last message that was replied to.
func (p *scene) says(lines ...string) (told string) {
	p.Helper()
	for _, line := range lines {
		who, text, _ := strings.Cut(line, ": ")
		var s *seat
		told, s = p.next(who)
		s.reply(text)
	}
	return told
}

const (
	doubts  = "a: TO THE ADVISER:\nWhy cents?"
	objects = "b: Because of rounding.\nVERDICT: OBJECT"
)

func TestTheyDiscussBeforeTheWork(t *testing.T) {
	for _, c := range []struct {
		name  string
		says  []string
		told  []string // the last message to the lead
		not   string
		lead  string
		other string
	}{
		{"it only asked", []string{doubts, "b: Because of rounding.\nVERDICT: ANSWERED"},
			[]string{"Your adviser answers:\n--- advice ---\nBecause of rounding.\nVERDICT: ANSWERED\n--- end of the advice ---", "Now do what the user asked", "Marshal wrote this message"}, "Add a price",
			"2 to-adviser asked to=second, 4 to-adviser went-on to=", "1 guidance guidance-given to=lead, 3 answer answered to=lead"},
		{"the adviser takes it back at last", []string{doubts, objects, doubts, "b: You are right.\nVERDICT: AGREE"},
			[]string{"You are right.\nVERDICT: AGREE", "The discussion before the work is over."}, "The user chose",
			"2 to-adviser asked to=second, 4 to-adviser asked to=second, 6 to-adviser went-on to=", "1 guidance guidance-given to=lead, 3 answer objected to=lead, 5 answer answered to=lead"},
		{"without a verdict", []string{doubts, "b: Hm."}, []string{"--- advice ---\nHm.\n--- end"}, "VERDICT",
			"2 to-adviser asked to=second, 4 to-adviser went-on to=", "1 guidance guidance-given to=lead, 3 answer no-verdict to=lead"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDuo()
			h := d.taught()
			defer h.Close()
			p := d.plays(t, h, "Add a price")
			p.says("b: "+useCents, c.says[0])
			text := p.says(c.says[1])
			contains(t, text, "A (A1) has not begun yet and says to you:\n--- A (A1) ---\nWhy cents?\n--- end ---", "VERDICT: OBJECT")
			if strings.Contains(text, "Add a price") || strings.Contains(text, "TO THE ADVISER") {
				t.Errorf("the adviser was told:\n%s", text)
			}
			p.says(c.says[2:]...)
			text = p.says("a: Done.")
			contains(t, text, c.told...)
			if strings.Contains(text, c.not) || strings.Contains(text, "One build runs.") {
				t.Errorf("the lead was told:\n%s", text)
			}
			all := rest(t, p.events)
			if last := all[len(all)-1]; last.Kind != Finished || strings.Count(only(all, SeatLead)+only(all, SeatSecond), "voice-ended") != 2 {
				t.Errorf("%+v", all)
			}
			turn := last(t, h, p.id)
			if got := exchanges(turn.Reply); got != c.lead || strings.Contains(spoken(turn.Reply), "TO THE ADVISER") {
				t.Errorf("the lead's: %s %s", got, spoken(turn.Reply))
			}
			if got := exchanges(turn.SecondReply.Reply); got != c.other {
				t.Errorf("the adviser's: %s", got)
			}
			// Neither hears any of it again with the next message.
			p.events = h.Take(context.Background(), Message{Conversation: p.id, Text: "Thanks"})
			for _, line := range []string{"b: " + nothingToAdd, "a: Yes."} {
				if text = p.says(line); strings.Contains(text, "cents") || strings.Contains(text, "rounding") || strings.Contains(text, "Hm.") {
					t.Errorf("told again:\n%s", text)
				}
			}
			rest(t, p.events)
		})
	}
}

// When they do not agree the user decides with one click, and the lead does the work then.
func TestTheUserDecidesWhoseWay(t *testing.T) {
	for choice, told := range map[string]string{"lead": "The user chose your plan. Follow your own last recommendation. Do not follow the adviser's alternative.", "adviser": "The user chose the adviser's plan. Follow the adviser's last recommendation. Do not follow your own alternative."} {
		d := newDuo()
		h := quick(d.Needs)
		p := d.plays(t, h, "Add a price")
		p.says("b: "+useCents, doubts, objects, doubts, objects)
		all := until(t, p.events, Asked)
		ask := all[len(all)-1]
		q := ask.Question
		if ask.Voice != SeatLead || len(q.Choices) != 2 || q.Choices[0].Label != "Go the lead's way" || q.Choices[1].Label != "Go the adviser's way" || q.At.IsZero() || !strings.Contains(q.Text, "do not agree") {
			t.Fatalf("%+v", ask)
		}
		eventually(t, "the question is saved", func() bool {
			r := saved(t, d.Store, p.id).Reply
			return r[len(r)-1].Question != nil && r[len(r)-1].Question.Answer == ""
		})
		must(t, h.AnswerWith(p.id, q.ID, choice, "Think of rounding."))
		text := p.says("a: TO THE ADVISER:\nI still doubt it, and it is done.")
		contains(t, text, "Because of rounding.\nVERDICT: OBJECT", told, "The user wrote with it: Think of rounding.", "Do not write to the adviser any more.")
		all = rest(t, p.events)
		if all[0].Kind != Answered || all[0].Question.Answer != choice || all[len(all)-1].Kind != Finished || len(d.sent) != 6 {
			t.Errorf("%+v", all)
		}
		if n := strings.Count(only(all, SeatLead)+only(all, SeatSecond), "exchanged"); n != 2 { // only the last word is told after the click
			t.Errorf("%d exchanges are told after the click", n)
		}
		turn := last(t, h, p.id)
		if got := exchanges(turn.Reply); got != "2 to-adviser asked to=second, 4 to-adviser asked to=second, 6 to-adviser went-on to=" {
			t.Errorf("the lead's: %s", got)
		}
		if got := exchanges(turn.SecondReply.Reply); !strings.HasSuffix(got, "5 answer objected to=lead") {
			t.Errorf("the adviser's: %s", got)
		}
		if got := turn.Reply[4]; got.Question == nil || got.Question.Answer != choice || got.Question.Words != "Think of rounding." {
			t.Errorf("the saved question: %+v", turn.Reply)
		}
		if h.waits(p.id) {
			t.Error("the words with the click wait as a message")
		}
		h.Close()
	}
}

func (h *Head) waits(id string) bool {
	all, _ := h.Waiting(id)
	return len(all) > 0
}

// The lead has ended without working, so it is always told to work when its adviser falls out.
func TestAnAdviserFallsOutOfTheDiscussion(t *testing.T) {
	for name, falls := range map[string]func(*seat){
		"fails":    func(s *seat) { s.says <- Event{Kind: Failed, Text: "It broke."} },
		"silent":   func(s *seat) { s.says <- Event{Kind: Finished} },
		"too long": func(s *seat) { s.says <- Event{Kind: TextPiece, Text: "Well. I think"} },
	} {
		d := newDuo()
		h := connected(d.Needs)
		h.within.answer = 50 * time.Millisecond
		p := d.plays(t, h, "Add a price")
		p.says("b: "+useCents, doubts)
		_, s := p.next("b")
		falls(s)
		text := p.says("a: Done.")
		contains(t, text, "Your adviser cannot answer any more. Decide yourself.", "Do now what the user asked")
		if strings.Contains(text, "Well.") || strings.Contains(text, "advice") {
			t.Errorf("%s: the lead was told:\n%s", name, text)
		}
		all := rest(t, p.events)
		turn := last(t, h, p.id)
		want := "1 guidance guidance-given to=lead, 3 answer not-reached to="
		if name == "too long" {
			want = "1 guidance guidance-given to=lead, 3 answer stopped to="
		}
		if got := exchanges(turn.SecondReply.Reply); got != want || all[len(all)-1].Kind != Finished || turn.State != TurnFinished {
			t.Errorf("%s: %s %+v", name, got, turn)
		}
		h.Close()
	}
}

// A Stop and the end of Marshal at each moment of a discussion.
func TestStopAndCrashInADiscussion(t *testing.T) {
	objecting := []string{"b: " + useCents, doubts, objects, doubts}
	for _, at := range []struct {
		name   string
		before []string
		who    string // speaks at that moment; "" while the user is asked
		goesOn string // what the lead is told next without its adviser; "" when it works already
		again  string // the exchanges of the one who spoke
	}{
		{"guidance", nil, "b", "The user's message:\n\nAdd a price", "1 guidance stopped to="},
		{"the lead begins", objecting[:1], "a", "", "2 to-adviser stopped to="},
		{"the lead works", objecting[:1], "a", "", "2 to-adviser stopped to="},
		{"an answer", objecting[:2], "b", "Your adviser cannot answer any more", "1 guidance guidance-given to=lead, 3 answer stopped to="},
		{"the lead answers", objecting[:3], "a", "", "2 to-adviser asked to=second, 4 to-adviser stopped to="},
		{"the last answer", objecting, "b", "Your adviser cannot answer any more", "1 guidance guidance-given to=lead, 3 answer objected to=lead, 5 answer stopped to="},
		{"the user is asked", append(objecting[:4:4], objects), "", "Your adviser cannot answer any more", "1 guidance guidance-given to=lead, 3 answer objected to=lead, 5 answer objected to="},
		{"the last word", append(objecting[:4:4], "b: You are right.\nVERDICT: AGREE"), "a", "", "2 to-adviser asked to=second, 4 to-adviser asked to=second, 6 to-adviser stopped to="},
	} {
		// reaches plays up to that moment, where the one who speaks has said a word.
		reaches := func(t *testing.T) (p *scene, speaks *seat) {
			d := newDuo()
			h := quick(d.Needs)
			p = d.plays(t, h, "Add a price")
			p.says(at.before...)
			if at.who == "" {
				until(t, p.events, Asked)
				eventually(t, "it is saved", func() bool { return exchanges(saved(t, d.Store, p.id).SecondReply.Reply) == at.again })
			} else {
				_, speaks = p.next(at.who)
				if at.name == "the lead works" {
					speaks.changes("price.go")
				}
				speaks.says <- Event{Kind: TextPiece, Text: "Half"}
				eventually(t, "it is saved", func() bool {
					turn := saved(t, d.Store, p.id)
					return strings.HasSuffix(spoken(turn.Reply), "Half") || strings.HasSuffix(spoken(turn.SecondReply.Reply), "Half")
				})
			}
			_, err := h.Queue(Message{Conversation: p.id, Text: "later"})
			must(t, err)
			return p, speaks
		}
		// stands says what is saved of the one who spoke.
		stands := func(t *testing.T, turn Turn) {
			t.Helper()
			parts := turn.SecondReply.Reply
			if at.who == "a" {
				parts = turn.Reply
			}
			if got := exchanges(parts); got != at.again || at.who != "" && !strings.HasSuffix(spoken(parts), "Half") {
				t.Errorf("saved: %s %q", got, spoken(parts))
			}
		}
		for _, who := range []Seat{"", SeatLead} {
			t.Run(at.name+", Stop of "+string(who), func(t *testing.T) {
				p, _ := reaches(t)
				defer p.h.Close()
				if !p.h.StopOneTurn(p.id, p.turn, who) {
					t.Fatal("no Stop")
				}
				all := rest(t, p.events)
				if end := all[len(all)-1]; end.Kind != Finished || !end.Stopped || end.EndedByMarshal {
					t.Errorf("%+v", end)
				}
				turn := last(t, p.h, p.id)
				stands(t, turn)
				if turn.State != TurnStopped || turn.CutOff || turn.SecondReply.State != TurnStopped || turn.SecondReply.CutOff || texts(t, p.h, p.id) != "later*" {
					t.Errorf("%+v %+v", turn, turn.SecondReply)
				}
				if len(p.d.sent) != len(at.before)+len(at.who) {
					t.Errorf("sent after the Stop: %q", p.d.sent)
				}
			})
		}
		t.Run(at.name+", Stop of the adviser", func(t *testing.T) {
			p, speaks := reaches(t)
			defer p.h.Close()
			if !p.h.StopOneTurn(p.id, p.turn, SeatSecond) || p.h.StopOneTurn(p.id, p.turn, SeatSecond) {
				t.Fatal("a Stop counts once")
			}
			if at.goesOn != "" {
				contains(t, p.works("price.go", "Done."), at.goesOn)
			} else {
				speaks.changes("round.go")
				speaks.reply(" done.")
			}
			all := rest(t, p.events)
			if end := all[len(all)-1]; end.Kind != Finished || end.Stopped {
				t.Errorf("%+v", end)
			}
			if at.who == "" && all[0].Kind != Withdrawn {
				t.Errorf("the question stays: %+v", all)
			}
			// The change is not looked at: the adviser hears of what waited next.
			contains(t, p.says("b: "+nothingToAdd), "Before A (A1) begins", "The user's message:\n\nlater")
			p.says("a: Later.")
			eventually(t, "what waited is answered", func() bool { turn := last(t, p.h, p.id); return turn.Text == "later" && turn.State == TurnFinished })
			c, err := p.h.Open(p.id)
			must(t, err)
			turn := c.Turns[0]
			if at.who != "a" {
				stands(t, turn)
			}
			if turn.State != TurnFinished || turn.SecondReply.State != TurnStopped || turn.SecondReply.EndedByMarshal || !strings.HasSuffix(strings.ToLower(spoken(turn.Reply)), "done.") {
				t.Errorf("%+v %+v", turn, turn.SecondReply)
			}
		})
		t.Run(at.name+", closed", func(t *testing.T) {
			p, _ := reaches(t)
			p.h.Close()
			rest(t, p.events)
			h := connected(p.d.Needs)
			defer h.Close()
			turn := last(t, h, p.id)
			stands(t, turn)
			if turn.State != TurnStopped || !turn.CutOff || turn.SecondReply.State != TurnStopped || !turn.SecondReply.CutOff || texts(t, h, p.id) != "later*" {
				t.Errorf("%+v %+v %s", turn, turn.SecondReply, texts(t, h, p.id))
			}
			must(t, h.SendAgain(p.id, p.turn))
			contains(t, p.says("b: "+nothingToAdd), "Before A (A1) begins", "The user's message:\n\nAdd a price")
			contains(t, p.says("a: Done."), "The user's message:\n\nAdd a price")
		})
		t.Run(at.name+", crash", func(t *testing.T) {
			p, _ := reaches(t)
			h, d := p.d.killed(t)
			defer p.h.Close()
			defer h.Close()
			turn := last(t, h, p.id)
			stands(t, turn)
			if turn.State != TurnStopped || !turn.CutOff || !turn.SecondReply.CutOff {
				t.Fatalf("%+v", turn)
			}
			must(t, h.SendAgain(p.id, p.turn))
			contains(t, d.speaks(t, "second b", 1, nothingToAdd), "Before A (A1) begins", "Give your advice anew", "The user's message:\n\nAdd a price")
			contains(t, d.speaks(t, "lead a", 1, "Done."), "The user's message:\n\nAdd a price")
			eventually(t, "it is over", func() bool {
				c, err := h.Open(p.id)
				must(t, err)
				return len(c.Turns) > 1 && c.Turns[1].State == TurnFinished
			})
		})
	}
}

// killed is what a Marshal finds that starts now, while another one still runs.
func (d *duo) killed(t *testing.T) (*Head, *duo) {
	t.Helper()
	other := newDuo()
	for _, kind := range []string{"conversation", "turn"} {
		all, err := d.Store.List(kind)
		must(t, err)
		for _, r := range all {
			must(t, other.Store.Save(r))
		}
	}
	return connected(other.Needs), other
}

// Another engine that takes the place of the lead after a limit hears what it may hear of the
// discussion. The adviser that leads now has no adviser.
func TestAnotherEngineTakesOverInADiscussion(t *testing.T) {
	for _, c := range []struct {
		name, takes string
		may         bool
	}{{"it may hear it", "c", true}, {"it may not", "c", false}, {"the adviser", "b", true}} {
		t.Run(c.name, func(t *testing.T) {
			d := newDuo()
			d.TakeOver = func(string, string) []OtherEngine { return []OtherEngine{{ID: c.takes, Title: "Other"}} }
			d.Start = func() EngineChoice { return EngineChoice{Engine: "b", Model: "b1"} }
			d.ReplayFor = func(engine string) Replay {
				p := allowHistory(engine)
				p.Allow = func(_ []string, _ time.Time, texts ...string) bool {
					return engine != "c" || c.may || !strings.Contains(strings.Join(texts, " "), "rounding")
				}
				return p
			}
			h := connected(d.Needs)
			defer h.Close()
			p := d.plays(t, h, "Add a price")
			p.says("b: "+useCents, doubts, objects)
			_, lead := p.next("a")
			lead.says <- Event{Kind: Failed, Limit: &Limit{}, Text: "Limit reached."}
			all := until(t, p.events, Asked)
			must(t, h.Answer(p.id, all[len(all)-1].Question.ID, "engine:"+c.takes))
			text, taker := d.got(t, "lead "+c.takes, 1)
			contains(t, text, "The user's message:\n\nAdd a price")
			if strings.Contains(text, "rounding") != c.may {
				t.Errorf("told:\n%s", text)
			}
			taker.reply("TO THE ADVISER:\nWho are you?")
			if c.takes == "b" {
				text, taker = d.got(t, "lead b", 2)
				contains(t, text, "cannot answer any more")
				taker.reply("Done.")
			} else {
				contains(t, p.says("b: Your adviser.\nVERDICT: ANSWERED"), "Who are you?")
				text, taker = d.got(t, "lead c", 2)
				contains(t, text, "Your adviser.", "The discussion before the work is over.")
				taker.reply("Done.")
			}
			rest(t, p.events)
			if turn := last(t, h, p.id); turn.State != TurnFinished || turn.Engine != c.takes || spoken(turn.Reply) != "Why cents?\n\nWho are you?\n\nDone." {
				t.Errorf("%+v %q", turn, spoken(turn.Reply))
			}
		})
	}
}

// After a Forget in the middle of a discussion nothing that was said in it is carried on.
func TestAForgetStopsTheDiscussion(t *testing.T) {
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
	d.mu.Lock()
	revision = "after"
	d.mu.Unlock()
	lead.reply("TO THE ADVISER:\nWhy cents?")
	all := rest(t, p.events)
	turn := last(t, h, p.id)
	if len(d.sent) != 2 || all[len(all)-1].Kind != Failed || turn.Failure != withheld || turn.State != TurnFailed || exchanges(turn.Reply) != "2 to-adviser asked to=, 4 to-adviser not-reached to=" {
		t.Errorf("sent %d, %s, %+v", len(d.sent), exchanges(turn.Reply), turn)
	}
}
