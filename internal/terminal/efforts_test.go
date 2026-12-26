package terminal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// levelled is a user with two models whose usual efforts are not the same.
func levelled() (*world, Needs, chan Next) {
	w, needs := joined()
	levels := []Effort{{"medium", "Medium"}, {"high", "High"}}
	needs.Engines = func(context.Context) ([]Engine, Choice, error) {
		return []Engine{{ID: "one", Name: "Engine One", Usual: "big", Models: []Model{
			{ID: "big", Name: "Big", Levels: levels, UsualEffort: "high"},
			{ID: "middle", Name: "Middle", Levels: levels, UsualEffort: "medium"},
			{ID: "little", Name: "Little"}}}}, Choice{}, nil
	}
	ready := make(chan Next, 8)
	needs.GetReady = func(_ context.Context, n Next) { ready <- n }
	return w, needs, ready
}

// The effort in the last line is the one that is got ready and sent, also when only the
// model was chosen.
func TestShownEffortIsSent(t *testing.T) {
	w, needs, ready := levelled()
	s := sit(t, needs)
	s.sees("Engine One Big High")
	s.menu("Model and effort")
	s.tap("Middle")
	s.lastHas("Engine One Middle Medium")
	if n := <-ready; n.Lead != (Choice{EngineID: "one", ModelID: "middle", Effort: "medium"}) {
		t.Errorf("got ready %+v", n)
	}
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.sent(s.say(w, "build it"), "", "one", "middle", "medium")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
}

// A conversation in which nobody chose anything goes on with what it began with when the
// usual changes, and the last line says the same.
func TestUsualIsHeld(t *testing.T) {
	w, needs, _ := levelled()
	engines, usual := needs.Engines, make(chan string, 1)
	usual <- "big"
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, _, _ := engines(ctx)
		all[0].Usual = <-usual
		usual <- all[0].Usual
		return all, Choice{}, nil
	}
	s := sit(t, needs)
	s.sees("Engine One Big High")
	s.sent(s.say(w, "first"), "", "one", "big", "high")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
	<-usual
	usual <- "middle"
	s.menu("Model and effort") // asks for the engines again
	s.until("know the new usual", func() bool {
		return s.within(func(w *window) bool { return w.engines[0].Usual == "middle" })
	})
	s.sees("● Big")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.lastHas("Engine One Big High")
	w.stream = make(chan Event)
	s.sent(s.say(w, "second"), "c1", "one", "big", "high")
	s.ends(w, Event{Kind: Finished})
	s.menu("Model and effort")
	s.tap("  Middle") // it does not take over an effort that nobody chose
	s.lastHas("Engine One Middle Medium")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.sent(s.say(w, "third"), "c1", "one", "middle", "medium")
	s.ends(w, Event{Kind: Finished})
}

// A new conversation begins with what is usual then, not with what the last one was held with.
func TestNewConversationTakesTheUsual(t *testing.T) {
	w, needs, _ := levelled()
	s := sit(t, needs)
	s.sees("Engine One Big High")
	s.say(w, "first")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
	s.post(func(w *window) { w.newConversation() })
	s.until("begin anew", func() bool {
		return s.within(func(w *window) bool { return w.main.conversation == "" && w.picks == 0 && w.choice == Choice{} })
	})
}

// An effort that a model does not have is neither shown nor sent; while it is not known
// which ones there are, it stays.
func TestEffortOfAnotherModel(t *testing.T) {
	_, needs, _ := levelled()
	engines, _, _ := needs.Engines(context.Background())
	w := &window{engines: engines}
	for model, want := range map[string]string{"middle": "medium", "little": "", "unknown": "max"} {
		if c := w.whole(Choice{EngineID: "one", ModelID: model, Effort: "max"}); c.Effort != want {
			t.Errorf("%s has %q", model, c.Effort)
		}
	}
	w.engines[0].Coming = true
	if c := w.whole(Choice{EngineID: "one", ModelID: "little", Effort: "max"}); c.Effort != "max" {
		t.Errorf("it is lost before the efforts are known: %+v", c)
	}
}

// ordered is a worker that was ordered in the chat.
type ordered struct {
	mu     sync.Mutex
	asks   string
	stream chan Event
	did    chan string
}

func (o *ordered) set(asks string) { o.mu.Lock(); defer o.mu.Unlock(); o.asks = asks }

func (o *ordered) work() Work {
	return Work{
		Functions: func(context.Context) []Function { return nil },
		Jobs: func() []WorkJob {
			o.mu.Lock()
			defer o.mu.Unlock()
			return []WorkJob{{ID: "r7", What: "build", Run: "r7", Title: "Dig a pond", Asks: o.asks}}
		},
		Watch:     func(context.Context, string) (<-chan Event, bool) { return o.stream, true },
		AnswerJob: func(job, question, choice string) error { o.set(""); o.did <- job + question + choice; return nil },
		Tell:      func(_ context.Context, run, words string) error { o.did <- run + words; return nil },
		StopJob:   func(string) {},
	}
}

func (o *ordered) question(id, text string) Event {
	return Event{Kind: Question, Job: "r7", QuestionID: id, Text: text,
		Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}
}

// A worker that was ordered in the chat is allowed in the chat with one click. A question
// that has its answer already is not asked there again.
func TestWorkerIsAllowedInTheChat(t *testing.T) {
	_, needs := joined()
	o := &ordered{asks: "q2", stream: make(chan Event), did: make(chan string, 4)}
	needs.Work = o.work()
	s := sit(t, needs)
	s.sees("[ 1 at work ]")
	o.stream <- o.question("q1", "Answered before?")
	o.stream <- o.question("q2", "May it start?")
	s.sees("May it start?")
	s.show("A WORKER ASKS IN THE CHAT")
	if text := s.glass.text(); strings.Contains(text, "Answered before?") || !strings.Contains(text, "Build: Dig a pond") || !strings.Contains(text, "A new conversation") {
		t.Fatalf("another card:\n%s", text)
	}
	s.tap("[ Yes ]")
	s.did(o.did, "r7q2y")
	s.loses("May it start?")
	s.sees("A new conversation") // the screen stays

	o.set("q3")
	o.stream <- o.question("q3", "And change the fence?\n"+strings.Repeat("- old\n+ new\n", 30))
	s.sees("And change the fence?")
	s.sees("more lines ]")
	s.post(func(w *window) {
		_, card := w.asker()
		w.actOn(card.All.ID)
	})
	s.loses("more lines ]")
	s.tap("[ No, and say why ]")
	s.sees("What is it to know?")
	s.press("Not the fence")
	s.tap("[ Say no ]")
	s.did(o.did, "r7q3n")
	s.did(o.did, "r7Not the fence")
	s.loses("And change the fence?")

	o.set("q4")
	o.stream <- o.question("q4", "And the gate?")
	s.sees("And the gate?")
	o.set("") // another window was first
	s.loses("And the gate?")
	o.stream <- Event{Kind: Finished, Job: "r7"}
	close(o.stream)
	s.sees("Build: Dig a pond has finished.")
}

// A question that has just come under the pointer is not answered by a click that was
// meant for what stood there.
func TestWorkerCardHoldsClicksBack(t *testing.T) {
	_, needs := joined()
	needs.Work = (&ordered{}).work()
	frame(needs, 100, 30, func(w *window) {
		add := func(id string) *talk {
			k := &talk{job: &job{id: id, what: "build", title: "Build: " + id, told: true}}
			k.turn = &turn{began: true, cancel: func() {}}
			w.jobs = append(w.jobs, k)
			w.question(k, k.turn, (&ordered{}).question("q", "May "+id+" start?"))
			return k
		}
		first, second := add("a"), add("b")
		w.moved = time.Time{}
		w.paint()
		if w.moved.IsZero() || w.card() == nil || w.card().Title != "Build: a" {
			t.Fatalf("the card is %+v", w.card())
		}
		yes := w.card().Choices[0].ID
		w.answered(first, first.turn, first.turn.asked[0], "y", "")
		w.moved = time.Time{}
		w.paint()
		if w.moved.IsZero() || w.card().Title != "Build: b" {
			t.Fatalf("the card is %+v", w.card())
		}
		w.actOn(yes) // painted for the first one
		if second.asking() == nil {
			t.Error("the other worker was allowed")
		}
	})
}

// What is put away here is told, so that it can go in the other windows too.
func TestPutAwayIsTold(t *testing.T) {
	away := make(chan string, 2)
	s, told := says(t, func(n *Needs) { n.PutAway = func(_ context.Context, id string) { away <- id } })
	told <- Said{ID: "held", Text: "An older Marshal has this folder open too."}
	s.tap("[ All right ]")
	s.did(away, "held")
	s.loses("Good to know")
}

// Changes of the user that are in the way of a merge are committed or put aside with one
// click, and the page says where they are.
func TestOwnChangesInTheWay(t *testing.T) {
	_, needs := joined()
	var mu sync.Mutex
	run := Run{ID: "r1", Task: Task{Title: "Water"}, State: RunFinished, Branch: "worker-1"}
	did := make(chan string, 2)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Runs:      func() ([]Run, error) { mu.Lock(); defer mu.Unlock(); return []Run{run}, nil },
		Accept: func(context.Context, string) (Delivery, error) {
			mu.Lock()
			defer mu.Unlock()
			run.InTheWay = []string{"beds.txt"}
			return Delivery{}, errors.New("Nothing was merged.")
		},
		AcceptPast: func(_ context.Context, id string, aside bool) (Delivery, string, error) {
			mu.Lock()
			defer mu.Unlock()
			run.State, run.InTheWay = RunAccepted, nil
			did <- fmt.Sprint(id, " ", aside)
			return Delivery{Into: "main"}, "Your changes to beds.txt are put aside.", nil
		},
	}
	s := sit(t, needs)
	s.post(func(w *window) { w.openRun("r1", w.closePage) })
	s.tap("[ Merge it into your branch ]")
	s.sees("Nothing was merged.")
	s.sees("beds.txt")
	s.sees("[ Commit my changes, then merge ]")
	s.show("IN THE WAY")
	s.tap("[ Put my changes aside, then merge ]")
	s.did(did, "r1 true")
	s.sees("Your changes to beds.txt are put aside.")
	s.loses("then merge ]")
}

// Work that has no yes to its start yet is not called at work.
func TestNotStartedYet(t *testing.T) {
	r := Run{State: RunRunning, Asks: true}
	if said := r.word(); !strings.HasPrefix(said, "not started") {
		t.Errorf("it says %q", said)
	}
	r.Asks = false
	if said := r.word(); said != "at work" {
		t.Errorf("it says %q", said)
	}
}
