package conversation

import (
	"context"
	"strings"
	"testing"
	"time"
)

func planOf(text string) Event {
	return Event{Kind: Asked, Question: Question{ID: "p " + text, Text: "Go on with this plan?", Plan: text,
		Choices: []Choice{{ID: "y", Label: "Approve"}, {ID: "n", Label: "Change it", No: true}}}}
}

// An engine that comes later knows the plan and what the user said to it.
func TestAPlanAndItsAnswerAreToldToWhoComesLater(t *testing.T) {
	d := newDuo()
	d.TakeOver = func(_, _ string) []OtherEngine { return []OtherEngine{{ID: "b", Title: "B"}} }
	h := connected(d.Needs)
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a"})
	_, s := d.got(t, "lead a", 1)
	s.says <- planOf("## Goal\nPaint the door")
	all := until(t, events, Asked)
	id, q := all[0].Conversation, all[len(all)-1].Question
	if q.Plan != "## Goal\nPaint the door" {
		t.Fatalf("the plan is not whole: %+v", q)
	}
	must(t, h.Answer(id, q.ID, "y"))
	s.says <- Event{Kind: Failed, Text: "Limit.", Limit: &Limit{}}
	all = until(t, events, Asked)
	must(t, h.Answer(id, all[len(all)-1].Question.ID, "engine:b"))
	text, s := d.got(t, "lead b", 1) // in the middle of the turn
	contains(t, text, `chose "Approve"`, "Paint the door")
	s.reply("Painted.")
	rest(t, events)

	events = h.Take(context.Background(), Message{Conversation: id, Text: "two", Engine: "c"})
	text, s = d.got(t, "lead c", 1) // and after it
	contains(t, text, `chose "Approve"`, "Paint the door", "Painted.")
	s.reply("Yes.")
	rest(t, events)
	if found, _ := h.Find("paint the door"); len(found) != 1 {
		t.Fatalf("found: %+v", found)
	}
	h.Close()
}

// A no to its plan can make an engine write another one. The second model ends there.
func TestTheSecondWritesNoPlansWithoutAnEnd(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	events := h.Take(context.Background(), Message{Text: "Go", Engine: "a", Second: &Voice{Engine: "b"}})
	_, lead := d.got(t, "lead a", 1)
	_, second := d.got(t, "second b", 1)
	second.says <- planOf("First plan")
	second.says <- planOf("Next plan") // its Cancel then ends the reply as failed
	all := until(t, events, VoiceEnded)
	if end := all[len(all)-1]; end.Voice != SeatSecond || end.Text != "" || end.Stopped {
		t.Fatalf("the end: %+v", end)
	}
	lead.reply("fine")
	id := rest(t, events)[0].Conversation
	r := last(t, h, id).SecondReply
	if r.State != TurnFinished || len(r.Reply) != 1 || strings.TrimSpace(r.Reply[0].Text) != "First plan" {
		t.Fatalf("saved: %+v", r)
	}
	h.Close()
}

// The windows name a model with each message, so all hear when another one answers now.
func TestEveryWindowHearsThatAnotherModelAnswers(t *testing.T) {
	d := newDuo()
	d.TakeOver = func(_, _ string) []OtherEngine { return []OtherEngine{{ID: "b", Title: "B"}} }
	h := connected(d.Needs)
	news := h.Watch(context.Background())
	voices := func(id, engine, model string) {
		t.Helper()
		for late := time.After(10 * time.Second); ; {
			select {
			case n := <-news:
				if n.Kind != NewsVoices {
					continue
				}
				if c, err := h.Open(id); err != nil || c.GoesOn.Engine != engine || c.GoesOn.Model != model {
					t.Fatalf("goes on with %+v %v", c.GoesOn, err)
				}
				return
			case <-late:
				t.Fatal("no news")
			}
		}
	}
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a", Model: "a1"})
	id := (<-events).Conversation
	_, s := d.got(t, "lead a", 1)
	s.reply("Yes.")
	rest(t, events)

	// A window that did not know of the choice in the other one sends to the model from before.
	must(t, h.SetVoices(id, Voice{Engine: "a", Model: "a2"}, nil))
	voices(id, "a", "a2")
	events = h.Take(context.Background(), Message{Conversation: id, Text: "two", Engine: "a", Model: "a1"})
	voices(id, "a", "a1")

	// Another engine takes over, and that is told while it still answers.
	_, s = d.got(t, "lead a", 2)
	s.says <- Event{Kind: Failed, Text: "Limit.", Limit: &Limit{}}
	all := until(t, events, Asked)
	must(t, h.Answer(id, all[len(all)-1].Question.ID, "engine:b"))
	_, s = d.got(t, "lead b", 1)
	voices(id, "b", "")
	s.reply("Yes.")
	rest(t, events)

	// The same model once more is no news.
	events = h.Take(context.Background(), Message{Conversation: id, Text: "three"})
	_, s = d.got(t, "lead b", 2)
	s.says <- Event{Kind: Failed, Text: "Stopped.", Facts: Facts{Engine: "B", TokensIn: 7, TokensOut: 3}}
	rest(t, events)
	if f := last(t, h, id).Facts; f.TokensIn != 7 || f.TokensOut != 3 {
		t.Fatalf("a reply that did not end well lost its tokens: %+v", f)
	}
	h.Close()
	for n := range news {
		if n.Kind == NewsVoices {
			t.Fatal("news of no change")
		}
	}
}
