package conversation

import (
	"slices"
	"strings"
	"testing"
)

// discusses is plays for a message with which the user asks for a discussion.
func (d *duo) discusses(t *testing.T, h *Head, text string) *scene {
	t.Helper()
	p := &scene{T: t, d: d, h: h, count: map[string]int{}}
	p.events = h.Take(t.Context(), Message{Text: text, Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}, Discuss: true})
	first := until(t, p.events, VoiceStarted)[0]
	p.id, p.turn = first.Conversation, first.Turn
	return p
}

const stands = "a: I agree with cents, and I will not round."

// The lead writes no marker line, as a real one did not in twelve of twelve orders. What it says
// goes to its adviser all the same, and it works only after the answer.
func TestTheUserAsksForADiscussion(t *testing.T) {
	d := newDuo()
	h := d.taught()
	defer h.Close()
	p := d.discusses(t, h, "Add a price")
	contains(t, p.says("b: "+useCents), "The user wants a discussion", "A (A1) will answer you before it changes anything", "The user's message:\n\nAdd a price")
	text := p.says(stands)
	contains(t, text, "--- advice ---\nUse cents, see price.go.\n--- end", "Do not begin yet", "whether you agree", "what you will do", "where you object")
	if !strings.HasSuffix(text, "The user's message:\n\nAdd a price") {
		t.Errorf("the user's message does not stand last:\n%s", text)
	}
	contains(t, p.says("b: Then say so in price.go.\nVERDICT: AGREE"), "has not begun yet and says to you:\n--- A (A1) ---\nI agree with cents, and I will not round.\n--- end ---")
	contains(t, p.works("price.go", "It is there."), "Your adviser answers:", "Then say so in price.go.\nVERDICT: AGREE", "Now do what the user asked")
	contains(t, p.says(agrees), "has done its work", "It is there.")
	all := rest(t, p.events)
	turn := last(t, h, p.id)
	if a, b := exchanges(turn.Reply), exchanges(turn.SecondReply.Reply); a != "2 to-adviser asked to=second, 4 to-adviser went-on to=second" ||
		b != "1 guidance guidance-given to=lead, 3 answer answered to=lead, 5 look agreed to=" || !turn.Discuss || all[len(all)-1].Kind != Finished {
		t.Errorf("%s\n%s\n%+v", a, b, turn)
	}

	// It counts for that message alone.
	p.events = h.Take(t.Context(), Message{Conversation: p.id, Text: "Thanks"})
	for _, line := range []string{"b: " + nothingToAdd, "a: Yes."} {
		if text := p.says(line); strings.Contains(text, "discussion") || strings.Contains(text, "Do not begin yet") {
			t.Errorf("told:\n%s", text)
		}
	}
	rest(t, p.events)
	if turn := last(t, h, p.id); turn.Discuss {
		t.Error("the next message is discussed too")
	}
}

// Where they do not agree the lead does not begin, whatever it writes, until the user has decided.
func TestTheUserEndsADiscussionThatWasAskedFor(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	p := d.discusses(t, h, "Add a price")
	p.says("b: "+useCents, "a: I object to cents.", objects)
	contains(t, p.says("a: I still object, and I will use euros."), "Your adviser answers:", "Because of rounding.\nVERDICT: OBJECT", "Do not begin yet")
	contains(t, p.says(objects), "I still object, and I will use euros.")
	all := until(t, p.events, Asked)
	must(t, h.Answer(p.id, all[len(all)-1].Question.ID, "lead"))
	contains(t, p.works("price.go", "Done."), "The user chose your plan. Follow your own last recommendation. Do not follow the adviser's alternative.", "The discussion before the work is over.")
	p.says(agrees)
	rest(t, p.events)
	turn := last(t, h, p.id)
	if a := exchanges(turn.Reply); a != "2 to-adviser asked to=second, 4 to-adviser asked to=second, 6 to-adviser went-on to=second" {
		t.Error(a)
	}
}

// How a discussion that was asked for goes when one of them does not keep to it. The message
// needs no change, so nobody asks why there is none, unless the lead held back by itself.
func TestADiscussionThatWasAskedForGoesOn(t *testing.T) {
	for _, c := range []struct {
		name  string
		plays func(*testing.T, *scene)
		lead  string
	}{
		{"the adviser has nothing to add", func(t *testing.T, p *scene) {
			p.says("b: " + nothingToAdd)
			contains(t, p.says("a: I will use cents."), "has nothing to add", "Do not begin yet", "The user's message:\n\nWhat does it cost?")
			contains(t, p.says("b: Good.\nVERDICT: AGREE"), "I will use cents.")
			p.says("a: 5 cents.")
		}, "2 to-adviser asked to=second, 4 to-adviser went-on to="},
		{"the adviser is not reached", func(t *testing.T, p *scene) {
			_, s := p.next("b")
			s.says <- Event{Kind: Failed, Text: "Nobody is signed in."}
			if text := p.says("a: 5 cents."); strings.Contains(text, "adviser") || strings.Contains(text, "Do not begin") {
				t.Errorf("told:\n%s", text)
			}
		}, "2 to-adviser went-on to="},
		{"the adviser falls out", func(t *testing.T, p *scene) {
			p.says("b: "+useCents, stands)
			_, s := p.next("b")
			s.says <- Event{Kind: Failed, Text: "It broke."}
			contains(t, p.says("a: 5 cents."), "Your adviser cannot answer any more", "Do now what the user asked")
		}, "2 to-adviser asked to=second, 4 to-adviser went-on to="},
		{"the lead has begun all the same", func(t *testing.T, p *scene) {
			p.says("b: " + useCents)
			p.works("price.go", "I agree, and it is done.")
			contains(t, p.says(agrees), "has done its work", "+ in price.go")
		}, "2 to-adviser asked to=second"},
		{"only the user changed something", func(t *testing.T, p *scene) {
			p.says("b: "+useCents, stands)
			contains(t, p.says("b: So.\nVERDICT: ANSWERED"), "has not begun yet")
			p.says("a: 5 cents.")
			p.says(agrees)
		}, "2 to-adviser asked to=second, 4 to-adviser went-on to=second"},
		{"the lead writes the marker too", func(t *testing.T, p *scene) {
			p.says("b: "+useCents, doubts)
			contains(t, p.says("b: So.\nVERDICT: ANSWERED"), "--- A (A1) ---\nWhy cents?\n--- end")
			p.says("a: 5 cents.")
		}, "2 to-adviser asked to=second, 4 to-adviser went-on to="},
		{"the lead says nothing", func(t *testing.T, p *scene) {
			p.says("b: "+useCents, "a: ")
			contains(t, p.says("b: Go on.\nVERDICT: AGREE"), "It wrote nothing.")
			p.says("a: 5 cents.")
		}, "2 to-adviser asked to=second, 4 to-adviser went-on to="},
		{"a last question", func(t *testing.T, p *scene) {
			p.says("b: "+useCents, stands)
			p.says("b: Good.\nVERDICT: AGREE", doubts)
			p.says("b: So.\nVERDICT: ANSWERED")
			contains(t, p.says("a: 5 cents."), "Do not write to the adviser any more.")
			p.decides("aside") // it held back once more, and by itself
			p.says("a: 5 cents, as I said.")
		}, "2 to-adviser asked to=second, 4 to-adviser asked to=second, 6 to-adviser went-on to=, 7 to-adviser went-on to="},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDuo()
			d.Outcome = func(string, string) Outcome { return Outcome{Look: c.name == "only the user changed something"} }
			h := connected(d.Needs)
			defer h.Close()
			p := d.discusses(t, h, "What does it cost?")
			c.plays(t, p)
			rest(t, p.events)
			if turn := last(t, h, p.id); exchanges(turn.Reply) != c.lead || turn.State != TurnFinished {
				t.Errorf("%s %+v", exchanges(turn.Reply), turn)
			}
		})
	}
}

// The wish stays with a message that waits, over a restart and when it is sent again. It is
// dropped where no adviser is asked.
func TestTheWishForADiscussionStaysWithItsMessage(t *testing.T) {
	d := newDuo()
	d.Alone = func(m Message) bool { return m.Text == "Plan the tree" }
	h := connected(d.Needs)
	p := d.plays(t, h, "First")
	p.next("b")
	_, err := h.Queue(Message{Conversation: p.id, Text: "Add a price", Discuss: true})
	must(t, err)
	h.Close()
	rest(t, p.events)
	h = connected(d.Needs)
	if all, err := h.Waiting(p.id); err != nil || len(all) != 1 || !all[0].Discuss {
		t.Fatalf("%+v %v", all, err)
	}
	must(t, h.GoOn(p.id))
	contains(t, p.says("b: "+useCents), "The user wants a discussion")
	p.next("a")
	h.Close()
	h = connected(d.Needs)
	turn := last(t, h, p.id)
	if !turn.Discuss || !turn.CutOff {
		t.Fatalf("%+v", turn)
	}
	must(t, h.SendAgain(p.id, turn.ID))
	contains(t, p.says("b: "+useCents), "The user wants a discussion")
	contains(t, p.says(stands, "b: Good.\nVERDICT: AGREE", "a: Done."), "Good.")
	eventually(t, "it is over", func() bool { turn := last(t, h, p.id); return turn.State == TurnFinished && turn.Discuss })
	free(t, h, p.id)

	for _, m := range []Message{{Text: "Only you", Who: SeatLead}, {Text: "Plan the tree"}} {
		m.Conversation, m.Discuss = p.id, true
		p.events = h.Take(t.Context(), m)
		if text := p.says("a: Yes."); strings.Contains(text, "Do not begin yet") {
			t.Errorf("told:\n%s", text)
		}
		rest(t, p.events)
		if turn := last(t, h, p.id); turn.Discuss {
			t.Errorf("%+v", turn)
		}
	}
	h.Close()

	one := newDuo()
	h = connected(one.Needs)
	defer h.Close()
	events := h.Take(t.Context(), Message{Text: "One model", Engine: "a", Discuss: true})
	if text := one.speaks(t, "lead a", 1, "Yes."); strings.Contains(text, "adviser") {
		t.Errorf("told:\n%s", text)
	}
	if turn := last(t, h, rest(t, events)[0].Conversation); turn.Discuss || slices.Contains(turn.Notes, aloneLine) {
		t.Errorf("%+v", turn)
	}
}

// The user stops one of them while the lead answers its adviser.
func TestStopWhileTheLeadAnswersItsAdviser(t *testing.T) {
	for _, who := range []Seat{SeatLead, SeatSecond} {
		d := newDuo()
		h := connected(d.Needs)
		p := d.discusses(t, h, "Add a price")
		p.says("b: " + useCents)
		_, lead := p.next("a")
		if !h.StopOneTurn(p.id, p.turn, who) {
			t.Fatal("no Stop")
		}
		want, state := "2 to-adviser stopped to=", TurnStopped
		if who == SeatSecond { // the lead was told not to begin, so it is told to
			lead.reply("I agree.")
			contains(t, p.says("a: 5 cents."), "Your adviser cannot answer any more", "Do now what the user asked")
			want, state = "2 to-adviser asked to=, 3 to-adviser went-on to=", TurnFinished
		}
		rest(t, p.events)
		if turn := last(t, h, p.id); exchanges(turn.Reply) != want || turn.State != state || turn.CutOff {
			t.Errorf("%s: %s %+v", who, exchanges(turn.Reply), turn)
		}
		h.Close()
	}
}
