package conversation

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A message can name a second itself, and an old conversation can have one from before. When
// nothing holds its engine it is not asked at all, the user is told why, and the lead answers.
func TestAnEngineThatNothingHoldsIsNotAsked(t *testing.T) {
	d := newDuo()
	d.Engine.Reads = func(string) Reading { return Reading{Modes: d.modes} }
	h := connected(d.Needs)
	events := h.Take(context.Background(), Message{Text: "Go", Engine: "a", Second: &Voice{Engine: "b"}})
	_, lead := d.got(t, "lead a", 1)
	all := until(t, events, VoiceEnded)
	end := all[len(all)-1]
	if end.Voice != SeatSecond || !strings.Contains(end.Text, "B cannot be the second model") || !end.Useless || end.Silent == nil || end.Silent.GoOnWith != SeatLead {
		t.Fatalf("%+v", end)
	}
	lead.reply("fine")
	rest(t, events)
	if turn := last(t, h, end.Conversation); turn.State != TurnFinished || turn.Useless || !turn.SecondReply.Useless || len(d.opened) != 1 {
		t.Fatalf("%+v %+v, %d sessions", turn, turn.SecondReply, len(d.opened))
	}
	h.Close()
}

// After the second broke its rule nothing says that the message should be sent again, and
// after a limit it is known that there is nothing to report.
func TestWhatDoesNotHelpAfterAFailure(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	ask := func(id string) (<-chan Event, *seat) {
		n := 1
		if id != "" {
			n = 2
		}
		events := h.Take(context.Background(), Message{Conversation: id, Text: "Edit", Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}, Who: SeatSecond})
		_, second := d.got(t, "second b", n)
		return events, second
	}
	events, second := ask("")
	second.says <- Event{Kind: ActivityStep, Activity: Activity{ID: "1", Title: "Change a.md", State: ActivityDone, Change: "+ x"}}
	all := rest(t, events)
	end := all[len(all)-1]
	if turn := last(t, h, end.Conversation); end.Kind != Failed || !end.Useless || end.Limited || !turn.Useless || !turn.SecondReply.Useless {
		t.Fatalf("%+v %+v", end, turn)
	}
	events, second = ask(end.Conversation)
	second.says <- Event{Kind: Failed, Text: "The limit is reached.", Limit: &Limit{Until: time.Now().Add(time.Hour)}}
	all = rest(t, events)
	end = all[len(all)-1]
	if turn := last(t, h, end.Conversation); end.Kind != Failed || end.Useless || !end.Limited || !turn.Limited || !turn.SecondReply.Limited {
		t.Fatalf("%+v %+v", end, turn)
	}
	h.Close()
}

// What the user writes with the Stop at a limit is told to every window and saved.
func TestWordsAtALimitAreKept(t *testing.T) {
	h := connected(Needs{Engine: scripted(Event{Kind: Failed, Text: "Limit.", Limit: &Limit{Until: time.Now().Add(time.Hour)}}), Store: memoryStore()})
	news := h.Watch(context.Background())
	events := h.Take(context.Background(), Message{Text: "one"})
	all := until(t, events, Asked)
	id := all[0].Conversation
	must(t, h.AnswerWith(id, all[len(all)-1].Question.ID, "stop", " Enough for today "))
	told := ""
	all = rest(t, events)
	for _, ev := range all {
		if ev.Kind == Answered {
			told = ev.Question.Words
		}
	}
	for n := range news {
		if n.Kind == NewsAnswered {
			if n.Question.Words != "Enough for today" {
				t.Errorf("the other window hears %+v", n.Question)
			}
			break
		}
	}
	turn := last(t, h, id)
	q := turn.Reply[len(turn.Reply)-1].Question
	if told != "Enough for today" || q == nil || q.Answer != "stop" || q.Words != told || !turn.Limited || !all[len(all)-1].Limited {
		t.Fatalf("told %q, saved %+v %+v", told, q, turn)
	}
	h.Close()
}

// In a mode in which the engine only reads, a change that it refused by itself did not fail.
// One that the user allowed and that then failed did, and so did any change in another mode.
func TestAChangeThatTheChosenModeRefusedIsDeclined(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	id, n := "", 0
	for mode, want := range map[string]string{"plan": "1", "ask": ""} {
		events := h.Take(context.Background(), Message{Conversation: id, Text: "Edit", Engine: "a", PermissionMode: mode})
		n++
		_, lead := d.got(t, "lead a", n)
		step := func(id string, s ActivityState, why string) {
			lead.says <- Event{Kind: ActivityStep, Activity: Activity{ID: id, Title: "Change a.md", State: s, Output: why}}
		}
		step("1", ActivityStarted, "")
		step("1", ActivityFailed, "It only reads.")
		step("2", ActivityStarted, "")
		lead.says <- Event{Kind: Asked, Question: Question{ID: "q", Text: "May I?", Choices: []Choice{{ID: "y"}, {ID: "n", No: true}}}}
		step("2", ActivityFailed, "The disk is full.")
		lead.reply("ok")
		told := ""
		for _, ev := range rest(t, events) {
			if id = ev.Conversation; ev.Kind == ActivityStep && ev.Activity.Declined {
				told += ev.Activity.ID
			}
		}
		saved := ""
		for _, p := range last(t, h, id).Reply {
			if p.Activity != nil && p.Activity.Declined {
				saved += p.Activity.ID
			}
		}
		if told != want || saved != want {
			t.Errorf("in %s: told %q, saved %q", mode, told, saved)
		}
	}
	h.Close()
}

// The first screen can name what was cut off, and whose reply it was, until it is decided.
func TestCutOffsAreNamed(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	events, id, lead, second := d.begun(t, h, "How?")
	if cuts, err := h.CutOffs(); err != nil || len(cuts) != 0 {
		t.Fatalf("while it runs: %+v %v", cuts, err)
	}
	lead.reply("1")
	second.reply("2")
	rest(t, events)
	free(t, h, id)
	for _, c := range []struct {
		lead, second bool
		who          Seat
	}{{true, true, ""}, {true, false, SeatLead}, {false, true, SeatSecond}} {
		must(t, h.changeLast(id, func(t *Turn) error {
			t.State, t.CutOff, t.EndedByMarshal, t.SecondReply.CutOff = TurnFinished, c.lead, c.lead, c.second
			return nil
		}))
		cuts, err := h.CutOffs()
		if want := (CutOff{Conversation: id, Title: "How?", Turn: last(t, h, id).ID, Who: c.who}); err != nil || len(cuts) != 1 || cuts[0] != want {
			t.Fatalf("%+v: %+v %v", c, cuts, err)
		}
	}
	must(t, h.Leave(id, last(t, h, id).ID))
	if cuts, _ := h.CutOffs(); len(cuts) != 0 {
		t.Fatalf("after it was left: %+v", cuts)
	}
	h.Close()
}

// A model has one name on the screen: the title, however the engine spells it at the end.
// Another model, and one without a title, is named as the engine does.
func TestOneModelHasOneName(t *testing.T) {
	for _, c := range [][3]string{{"Stand-in Middle", "Stand In Middle", "Stand-in Middle"}, {"Large 5.1", "Large 5.2", "Large 5.2"}, {"large-5", "Large 5", "Large 5"}} {
		h := connected(Needs{Engine: scripted(Event{Kind: Finished, Facts: Facts{Engine: "A", Model: c[1]}}), Store: memoryStore(),
			Titles: func(string, string) (string, string) { return "A", c[0] }})
		all := rest(t, h.Take(context.Background(), Message{Text: "Go", Engine: "a", Model: "large-5"}))
		if got := all[len(all)-1].Facts.Model; got != c[2] {
			t.Errorf("%q and %q: %q", c[0], c[1], got)
		}
		h.Close()
	}
}
