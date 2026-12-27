package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const cutWords = "Marshal ended before this reply was complete."

// A reply that was cut off has two buttons. "Leave it" takes them away; "Send it
// again" shows the reply that then comes.
func TestCutOff(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	var mu sync.Mutex
	cut := []Past{{FromUser: true, Text: "Dig a hole", Turn: "t1"}, {Turn: "t1", CutOff: true, Stopped: true, Pieces: []PastPiece{{Text: "I began"}}}}
	past, runs := cut, false
	events := make(chan Event)
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		mu.Lock()
		defer mu.Unlock()
		return past, nil
	}
	needs.Follow = func(context.Context, string) (<-chan Event, bool) {
		mu.Lock()
		defer mu.Unlock()
		return events, runs
	}
	fails := true
	needs.SendAgain = func(_ context.Context, c, turn string) error {
		mu.Lock()
		defer mu.Unlock()
		did <- "again " + c + turn
		if fails {
			fails = false
			return errors.New("busy")
		}
		settled := slices.Clone(cut)
		settled[1].CutOff = false
		past, runs = append(settled, Past{FromUser: true, Text: "Dig a hole", Turn: "t2", Running: true}), true
		return nil
	}
	needs.Leave = func(_ context.Context, c, turn string) error {
		mu.Lock()
		defer mu.Unlock()
		did <- "leave " + c + turn
		past = slices.Clone(cut)
		past[1].CutOff = false
		return nil
	}
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees(cutWords)
	s.loses(stoppedWord)
	s.show("CUT OFF")
	s.tap("[ Leave it ]")
	s.did(did, "leave c1t1")
	s.loses(cutWords)
	s.sees(stoppedWord)

	mu.Lock()
	past = cut
	mu.Unlock()
	s.open("Fix the date")
	s.tap("[ Send it again ]")
	s.did(did, "again c2t1")
	s.sees("The message could not be sent again.")
	s.tap("[ Send it again ]") // it is offered again
	s.did(did, "again c2t1")
	events <- Event{Kind: TextPiece, Text: "Deep enough."}
	s.sees("Deep enough.")
	s.loses(cutWords)
	close(events)
}

// The first screen names every reply and every piece of work that was cut off, with a click
// that leads there, until the user has decided.
func TestFirstScreenNamesWhatWasCutOff(t *testing.T) {
	_, needs := joined()
	at := time.Date(2026, 1, 5, 13, 0, 0, 0, time.Local)
	needs.Conversations = func(context.Context, string) ([]Conversation, error) {
		return []Conversation{{ID: "p", Title: "Pinned and old", Pinned: true, At: at.Add(-99 * time.Hour)}, {ID: "a", Title: "The harbour", At: at},
			{ID: "b", Title: "The bridge", At: at.Add(-time.Hour)}, {ID: "c", Title: "The mill", At: at.Add(-2 * time.Hour)}}, nil
	}
	var settled, wentOn kept[bool]
	needs.OpenConversation = func(_ context.Context, id string) ([]Past, error) {
		lead, second := Past{Turn: "t", Pieces: inOne("I began")}, Past{Turn: "t", BySecond: true, By: swift, Pieces: inOne("My advice")}
		lead.CutOff, second.CutOff = id == "a" && !wentOn.get(), id == "b" && !settled.get()
		return []Past{{FromUser: true, Turn: "t", Text: "Look at it"}, lead, second}, nil
	}
	needs.CutOffs = func(context.Context) ([]CutReply, error) {
		var all []CutReply
		if !wentOn.get() {
			all = append(all, CutReply{Conversation: "a", Title: "The harbour", Lead: true})
		}
		if !settled.get() {
			all = append(all, CutReply{Conversation: "b", Title: "The bridge", Second: true})
		}
		return all, nil
	}
	news := make(chan News)
	needs.News = func(context.Context) <-chan News { return news }
	needs.SendAgain = func(context.Context, string, string) error { return nil }
	needs.Leave = needs.SendAgain
	var runs kept[[]Run]
	run := Run{ID: "r", Task: Task{Title: "Paint the door"}, State: RunStopped, CutOff: true, Branch: "b", Empty: true, Started: at}
	runs.set([]Run{run, {ID: "s", Task: Task{Title: "Stopped by me"}, State: RunStopped, Branch: "b"}})
	needs.Work.Runs = func() ([]Run, error) { return runs.get(), nil }
	needs.Work.Decline = func(context.Context, string, string) (Delivery, error) {
		declined := run
		declined.State = RunDeclined
		runs.set([]Run{declined})
		return Delivery{}, nil
	}
	s := sit(t, needs)
	s.sees("The reply in “The harbour”")
	s.sees("The reply of the second model in “The bridge”")
	s.sees("The work “Paint the door”")
	text := s.glass.text()
	if strings.Contains(text, "Stopped by me") {
		t.Fatal(text)
	}
	s.show("FIRST")

	wentOn.set(true)
	news <- News{Conversation: "a", Kind: ReplyBegan}
	s.loses("The reply in “The harbour”")
	news <- News{Conversation: "a", Kind: ReplyEnded}
	wentOn.set(false)
	s.menu("New conversation")
	s.sees("The reply in “The harbour”")

	settled.set(true) // in the other window
	news <- News{Conversation: "b", Kind: Settled}
	s.loses("The bridge")
	s.tap("[ Show the work “Paint the door” ]")
	s.sees("cut off")
	s.tap("[ Put it aside ]", "[ Close ]")
	s.loses("Paint the door")
	s.tap("[ Open “The harbour” ]")
	s.sees("[ Send it again ]")
	s.menu("New conversation")
	s.sees("The reply in “The harbour”")
	s.tap("[ Later ]")
	s.loses("The harbour”")
	close(news)
}

// Work that was cut off and that somebody has gone on with since is not named any more.
func TestCutWorkGoneOnWith(t *testing.T) {
	at := time.Date(2026, 1, 5, 13, 0, 0, 0, time.Local)
	cutOne := Run{ID: "r", Task: Task{Title: "Paint"}, State: RunStopped, CutOff: true, Started: at}
	for name, c := range map[string]struct {
		more []Run
		want int
	}{
		"alone":        {nil, 1},
		"gone on with": {[]Run{{ID: "s", From: "r", State: RunFailed, Branch: "b"}}, 0},
		"done anew":    {[]Run{{ID: "s", Task: Task{Title: "Paint"}, State: RunFinished, Branch: "b", Started: at.Add(time.Hour)}}, 0},
		"other work":   {[]Run{{ID: "s", Task: Task{Title: "Dig"}, State: RunFinished, Branch: "b", Started: at.Add(time.Hour)}}, 1},
	} {
		w := &window{needs: Needs{Work: Work{Runs: func() ([]Run, error) { return append([]Run{cutOne}, c.more...), nil }}}}
		all, _ := w.runs()
		if got := len(cutRuns(all)); got != c.want {
			t.Errorf("%s: %d", name, got)
		}
	}
}

// With CutOffs the window opens no conversation to find them, and older ones are named too.
// Work that had not begun can be built or put aside.
func TestToldWhatWasCutOff(t *testing.T) {
	_, needs := joined()
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		t.Error("a conversation was opened")
		return nil, nil
	}
	needs.SendAgain = func(context.Context, string, string) error { return nil }
	needs.Leave = needs.SendAgain
	needs.CutOffs = func(context.Context) ([]CutReply, error) {
		return []CutReply{{Conversation: "a", Title: "The harbour"}, {Conversation: "b", Title: "The bridge", Lead: true, Second: true}}, nil
	}
	var runs kept[[]Run]
	run := Run{ID: "r", Task: Task{ID: "1", Title: "Paint the door"}, State: RunStopped, CutOff: true}
	runs.set([]Run{run})
	needs.Work.Runs = func() ([]Run, error) { return runs.get(), nil }
	var built kept[Task]
	needs.Work.Build = func(_ context.Context, task Task, _ Choice) <-chan Event {
		built.set(task)
		done := make(chan Event)
		close(done)
		return done
	}
	needs.Work.Decline = func(context.Context, string, string) (Delivery, error) {
		declined := run
		declined.State = RunDeclined
		runs.set([]Run{declined})
		return Delivery{}, nil
	}
	s := sit(t, needs)
	s.sees("The reply in “The harbour”")
	s.sees("Both replies in “The bridge”")
	s.tap("[ Show the work “Paint the door” ]")
	s.sees("The worker had not begun yet.")
	s.tap("[ Put it aside ]", "[ Close ]")
	s.loses("Paint the door")
	runs.set([]Run{run})
	s.menu("Functions")
	s.tap("  All workers", "  Paint the door", "[ Build it now ]")
	s.sees("Build: Paint the door")
	s.until("build the task", func() bool { return built.get() == run.Task }) // its title is there a moment before
}

// What another window has decided about a cut-off reply takes the buttons away here.
func TestCutOffSettledElsewhere(t *testing.T) {
	_, needs := joined()
	var mu sync.Mutex
	past := []Past{{FromUser: true, Text: "Dig", Turn: "t1"}, {Turn: "t1", CutOff: true, Pieces: inOne("I began")}}
	news := make(chan News)
	defer close(news)
	needs.News = func(context.Context) <-chan News { return news }
	needs.Follow = func(context.Context, string) (<-chan Event, bool) { return nil, false }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) { mu.Lock(); defer mu.Unlock(); return past, nil }
	needs.SendAgain = func(context.Context, string, string) error { return nil }
	needs.Leave = needs.SendAgain
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("[ Send it again ]")
	mu.Lock()
	past = []Past{past[0], {Turn: "t1", EndedByMarshal: true, Pieces: inOne("I began")}}
	mu.Unlock()
	news <- News{Conversation: "c1", Kind: Settled}
	s.loses("[ Send it again ]")
	s.sees("I began")
}
