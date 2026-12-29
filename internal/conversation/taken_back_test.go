package conversation

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// known is time enough for Marshal to learn that an answer failed.
const known = 50 * time.Millisecond

// refusing lets no answer reach the engine: each try is told to tried, and fails when it is
// let go.
func (d *duo) refusing() (tried chan string, letGo chan struct{}) {
	tried, letGo = make(chan string, 9), make(chan struct{})
	d.Engine.Answer = func(_ Session, question, choice string) error {
		tried <- question + "=" + choice
		<-letGo
		return errors.New("This question is no longer open.")
	}
	return tried, letGo
}

// asks lets the adviser ask for something that it may not do.
func (s *seat) asks(question string) {
	s.says <- Event{Kind: Asked, Question: Question{ID: question, Text: "May I?", Choices: []Choice{{ID: "y"}, {ID: "n", No: true}}}}
}

// goesOn lets it say more, and reports whether its reply was still open for that.
func (s *seat) goesOn(all ...Event) bool {
	for _, ev := range all {
		select {
		case s.says <- ev:
		case <-time.After(2 * time.Second):
			return false
		}
	}
	return true
}

func takenBack(question string) Event {
	return Event{Kind: Withdrawn, Question: Question{ID: question}}
}

// An engine can take its question back in the moment in which Marshal says no to it. Nothing is
// left to refuse then, so the reply goes on, whichever of the two is heard first.
func TestAQuestionTakenBackBeforeTheNo(t *testing.T) {
	t.Parallel()
	for _, failsFirst := range []bool{false, true} {
		d := newDuo()
		tried, letGo := d.refusing()
		h := connected(d.Needs)
		events, id, second := d.begun(t, h, "Go")
		second.asks("q")
		<-tried
		if failsFirst {
			close(letGo)
			time.Sleep(known)
		}
		second.goesOn(takenBack("q"), Event{Kind: TextPiece, Text: "I read "})
		if !failsFirst {
			close(letGo)
			time.Sleep(known)
		}
		second.goesOn(Event{Kind: TextPiece, Text: "it."}, Event{Kind: Finished})
		d.speaks(t, "lead a", 1, "fine")
		end := endOf(rest(t, events), SeatSecond)
		got := last(t, h, id).SecondReply
		if end.Text != "" || got.State != TurnFinished || spoken(got.Reply) != "I read it." || !h.seconds.Has(id) {
			t.Errorf("fails first %v: %q, %+v", failsFirst, end.Text, got)
		}
		if len(tried) != 0 {
			t.Errorf("it was answered again: %s", <-tried)
		}
		h.Close()
	}
}

// Whatever the engine says why it does not take the no: only the news that this very question
// is taken back lets the reply go on. Without it the reply is ended, after a short wait or
// with the engine's own end.
func TestAnOpenQuestionThatCannotBeRefusedEndsTheReply(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		grace time.Duration
		says  []Event
	}{
		{"nothing comes", known, nil},
		{"it goes on", known, []Event{{Kind: TextPiece, Text: "I go on."}}},
		{"it ends", time.Minute, []Event{{Kind: Finished}}},
		{"another is taken back", known, []Event{takenBack("other")}},
		{"another is taken back and it ends", time.Minute, []Event{takenBack("other"), {Kind: Finished}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newDuo()
			tried, letGo := d.refusing()
			h := connected(d.Needs)
			defer h.Close()
			h.grace = c.grace
			events, id, second := d.begun(t, h, "Go")
			second.asks("q")
			second.asks("other")
			<-tried
			<-tried
			close(letGo)
			if c.grace > known {
				time.Sleep(known)
			}
			second.goesOn(c.says...)
			d.speaks(t, "lead a", 1, "fine")
			end := endOf(rest(t, events), SeatSecond)
			if got := last(t, h, id); !strings.Contains(end.Text, "could not be told no") || got.SecondReply.State != TurnFailed || got.State != TurnFinished || h.seconds.Has(id) {
				t.Errorf("%q, %+v", end.Text, got.SecondReply)
			}
		})
	}
}

// A question that was taken back is no yes: when the engine does it all the same, its reply is
// ended as ever, and it has heard nothing but no.
func TestAQuestionTakenBackAllowsNothing(t *testing.T) {
	t.Parallel()
	d := newDuo()
	tried, letGo := d.refusing()
	h := connected(d.Needs)
	defer h.Close()
	h.grace = time.Minute
	events, id, second := d.begun(t, h, "Go")
	second.asks("q")
	close(letGo)
	second.goesOn(takenBack("q"), Event{Kind: ActivityStep, Activity: Activity{ID: "1", Title: "Change a.md", State: ActivityDone, Change: "+ x"}})
	d.speaks(t, "lead a", 1, "fine")
	end := endOf(rest(t, events), SeatSecond)
	if !strings.Contains(end.Text, "changed a file") || last(t, h, id).SecondReply.State != TurnFailed || h.seconds.Has(id) {
		t.Errorf("%q", end.Text)
	}
	if said := <-tried; said != "q=n" || len(tried) != 0 {
		t.Errorf("it was told %s, and %d more", said, len(tried))
	}
}

// The news counts also when it comes after a second plan, with which the reply is over.
func TestAPlanTakenBackAfterTheNextOne(t *testing.T) {
	t.Parallel()
	d := newDuo()
	tried, letGo := d.refusing()
	d.Engine.Cancel = func(Session) error { return nil }
	h := connected(d.Needs)
	defer h.Close()
	h.grace = time.Minute
	events, id, second := d.begun(t, h, "Go")
	plan := func(id string) Event {
		return Event{Kind: Asked, Question: Question{ID: id, Plan: "Plan " + id, Choices: []Choice{{ID: "n", No: true}}}}
	}
	second.says <- plan("1")
	<-tried
	close(letGo)
	time.Sleep(known)
	second.goesOn(plan("2"), takenBack("1"), takenBack("2"), Event{Kind: Finished})
	d.speaks(t, "lead a", 1, "fine")
	end := endOf(rest(t, events), SeatSecond)
	if got := last(t, h, id).SecondReply; end.Text != "" || got.State != TurnFinished || !strings.Contains(spoken(got.Reply), "Plan 1") {
		t.Errorf("%q, %+v", end.Text, got)
	}
}

// The user's Stop does not wait for the news.
func TestAStopWhileAQuestionMayBeTakenBack(t *testing.T) {
	t.Parallel()
	d := newDuo()
	tried, letGo := d.refusing()
	h := connected(d.Needs)
	defer h.Close()
	h.grace = time.Minute
	events, id, second := d.begun(t, h, "Go")
	second.asks("q")
	<-tried
	close(letGo)
	time.Sleep(known)
	began := time.Now()
	if !h.StopTurn(id, last(t, h, id).ID) {
		t.Fatal("it does not run")
	}
	all := rest(t, events)
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the stop took %v", took)
	}
	if got := last(t, h, id); !all[len(all)-1].Stopped || got.SecondReply.State != TurnStopped || got.SecondReply.EndedByMarshal || got.SecondReply.Failure != "" {
		t.Errorf("%+v", got.SecondReply)
	}
}
