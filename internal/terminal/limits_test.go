package terminal

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

var limitChoices = []QuestionChoice{{ID: "now", Label: "Try again now"}, {ID: "stop", Label: "Stop", No: true}}

// What the user writes with a Stop at a limit stands on the card: at once, when the other
// window has written it, and when the conversation is opened again. When the answer comes
// too late, the words are back in the box.
func TestWordsAtALimit(t *testing.T) {
	w, needs := joined()
	did, answer := make(chan string, 1), make(chan error, 1)
	needs.AnswerWith = func(_ context.Context, _, q, choice, words string) error { did <- q + choice + words; return <-answer }
	ask := func(id string) Event {
		return Event{Kind: Question, Conversation: "c", QuestionID: id, Text: usedUp + "\nWhat now?", Choices: limitChoices}
	}
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- ask("q")
	s.tap("[ Stop, and say why ]")
	s.press("Enough for today")
	s.tap("[ Stop with these words ]")
	s.did(did, "qstopEnough for today")
	answer <- nil
	s.sees("→ Stop: Enough for today")
	w.stream <- ask("r")
	s.sees("[ Stop, and say why ]")
	w.stream <- Event{Kind: Answered, QuestionID: "r", Answer: "stop", Words: "Tomorrow"}
	s.sees("→ Stop: Tomorrow")

	w.stream <- ask("u")
	s.tap("[ Stop, and say why ]")
	s.press("Too late")
	s.tap("[ Stop with these words ]")
	s.did(did, "ustopToo late")
	w.stream <- Event{Kind: Finished, Stopped: true}
	close(w.stream)
	s.sees("Ready")
	answer <- errors.New("no")
	s.sees("Your words are in the box")
	s.until("have the words in the box", func() bool {
		return s.within(func(w *window) bool { return w.draft.String() == "Too late" })
	})

	text := frame(needs, 100, 30, func(w *window) {
		w.show("c2", []Past{{FromUser: true, Text: "dig"}, {Pieces: []PastPiece{{Question: &PastQuestion{Text: usedUp, Answer: "Stop", Words: "Enough", No: true}}}}})
	})
	if !strings.Contains(text, "→ Stop: Enough") {
		t.Fatal(text)
	}
}

// At a limit the figures are read again at once, and as long as a limit is known to be used
// up, no old figure of that engine stands in the last line or on the page.
func TestNoOldFiguresAtALimit(t *testing.T) {
	w, needs := joined()
	var asked, left kept[int]
	left.set(58)
	needs.Limits = func(context.Context) string {
		asked.set(asked.get() + 1)
		if left.get() == 0 {
			return "Engine One 5h limit 0% left"
		}
		return "Engine One 5h limit 58% left"
	}
	needs.Settings.Look = func(context.Context) <-chan Look {
		looks := make(chan Look, 1)
		looks <- Look{StatusLine: []string{"turn", "limits"}}
		return looks
	}
	s := sit(t, needs)
	s.lastHas("58% left")
	s.say(w, "dig")
	left.set(0)
	w.stream <- Event{Kind: Question, Conversation: "c", QuestionID: "q", Text: usedUp, Choices: limitChoices}
	s.lastHas("Engine One 5h limit 0% left")

	at := time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local)
	line := func(how func(*window)) string {
		rows := strings.Split(frame(needs, 120, 30, func(w *window) {
			w.now = func() time.Time { return at }
			w.engines, w.choice, _ = needs.Engines(context.Background())
			w.styled, w.style.StatusLine = true, []string{"turn", "limits"}
			w.limits = "Engine One 5h limit 58% left · Engine Two 5h limit 90% left"
			how(w)
		}), "\n")
		return rows[len(rows)-1]
	}
	used := &UsedUp{Engine: "one", Until: at.Add(34 * time.Minute)}
	met := func(w *window) { w.meets(used, at) }
	if l := line(met); !strings.Contains(l, "Engine One limit used up until 14:36 · Engine Two 5h limit 90% left") || strings.Contains(l, "58%") {
		t.Errorf("met: %q", l)
	}
	for name, how := range map[string]func(*window){
		"later":           func(w *window) { met(w); w.now = func() time.Time { return at.Add(time.Hour) } },
		"it works again":  func(w *window) { met(w); w.works("one"); w.meets(used, at.Add(-time.Minute)) },
		"one model only":  func(w *window) { w.meets(&UsedUp{Engine: "one", Until: used.Until, Model: true}, at) },
		"a run since":     func(w *window) { met(w); w.workedAt("one", at.Add(time.Minute)) },
		"nobody knows it": func(w *window) { w.meets(&UsedUp{Engine: "one"}, at) },
	} {
		if l := line(how); !strings.Contains(l, "58% left") || strings.Contains(l, "used up") {
			t.Errorf("%s: %q", name, l)
		}
	}
	if l := line(func(w *window) { met(w); w.limits = "Engine One 5h limit 0% left" }); !strings.Contains(l, "0% left") || strings.Contains(l, "used up") {
		t.Errorf("the figure says it: %q", l)
	}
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
	needs.Work.Decline = func(context.Context, string) (Delivery, error) {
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

// A design that is written while the user is in the conversation comes there.
func TestDesignComesToTheUser(t *testing.T) {
	_, needs := joined()
	stream := make(chan Event)
	var now kept[string]
	text := "# The beds\n\n" + strings.Repeat("- one more bed\n", 20) + "- the last bed"
	needs.Work = Work{Functions: func(context.Context) []Function { return nil },
		Design: func(context.Context, string, []File, Choice) <-chan Event { return stream },
		Goal:   func() (Goal, error) { return Goal{Orders: []string{"Make a garden"}, Design: now.get()}, nil }}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  What the tasks are for", "[ Let an engine write the design ]", "[ Write the design ]")
	stream <- Event{Kind: TextPiece, Job: "d", Text: "I look at the beds."}
	s.sees("I look at the beds.") // what the engine writes stands where it was ordered
	s.tap("[ Back to the conversation ]")
	now.set(text)
	stream <- Event{Kind: Finished, Job: "d"}
	close(stream)
	s.sees("The design is written")
	s.sees("Make a garden")
	s.sees("one more bed")
	s.show("DESIGN")
	s.tap("more lines ]")
	s.sees("the last bed")
	s.tap("[ All right ]")
	s.loses("the last bed")
}

// The name of the permission mode is shown whole or not at all, and before the project.
func TestPermissionIsNotCut(t *testing.T) {
	_, needs := joined()
	engines, _, _ := needs.Engines(context.Background())
	engines[0].Permissions, engines[0].UsualPermission = []Permission{{ID: "ask", Name: "Ask first"}}, "ask"
	seen := false
	for cols := 30; cols <= 120; cols++ {
		rows := strings.Split(frame(needs, cols, 30, func(w *window) {
			w.engines, w.project.Name, w.web = engines, "demo", "x"
			w.main.turn = &turn{began: true, cancel: func() {}, since: w.now()}
			w.question(w.main, w.main.turn, Event{Kind: Question, QuestionID: "q", Text: "Dig?", Choices: limitChoices})
		}), "\n")
		l := rows[len(rows)-1]
		whole := strings.Contains(l, "Ask first")
		if strings.Contains(l, "Ask") && !whole || seen && !whole || !strings.Contains(l, "Large") {
			t.Errorf("%d: %q", cols, l)
		}
		seen = seen || whole
		if cols == 80 && !whole {
			t.Errorf("80: %q", l)
		}
	}
}

// Work at its limit offers no report of a problem, says when it is free again only while
// that is ahead, and an earlier try of it stands with the earlier versions.
func TestLimitOfWorkIsNoProblem(t *testing.T) {
	_, needs := joined()
	needs.Install.PrepareReport = func(string) (Report, error) { return Report{}, nil }
	needs.Install.SendReport = func(context.Context, string) Outcome { return Outcome{} }
	at := time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local)
	for _, limited := range []bool{true, false} {
		text := frame(needs, 100, 30, func(w *window) {
			k := &talk{job: &job{what: "review", title: "Review", limited: limited}, trouble: true}
			w.jobs, w.at = []*talk{k}, k
		})
		if strings.Contains(text, "Report this") == limited {
			t.Error(text)
		}
	}
	old := Run{ID: "a", Task: Task{Title: "Paint"}, State: RunFailed, Branch: "b", Why: usedUp, Settled: true, Started: at.Add(-time.Hour), Limit: &UsedUp{Engine: "one", Until: at.Add(-time.Minute)}}
	last := Run{ID: "b", From: "a", Task: old.Task, State: RunFailed, Branch: "c", Why: usedUp, Started: at.Add(-time.Minute), Limit: old.Limit}
	needs.Work = Work{Functions: func(context.Context) []Function { return nil }, Runs: func() ([]Run, error) { return []Run{last, old}, nil }}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  All workers")
	s.sees("[ Show 1 earlier version ]")
	if n := strings.Count(s.glass.text(), "Paint"); n != 1 {
		t.Fatal(n, s.glass.text())
	}
	s.tap("  Paint")
	s.sees("was used up")
	if text := s.glass.text(); strings.Contains(text, "It is free again at") {
		t.Fatal(text)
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
	needs.Work.Decline = func(context.Context, string) (Delivery, error) {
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

// Work that ended well after another met the limit tells that there is room again, also to
// a window that is opened later.
func TestOldLimitOfWorkHidesNoFigures(t *testing.T) {
	_, needs := joined()
	now := time.Now()
	needs.Limits = func(context.Context) string { return "Engine One 5h limit 58% left" }
	needs.Settings.Look = func(context.Context) <-chan Look {
		looks := make(chan Look, 1)
		looks <- Look{StatusLine: []string{"turn", "limits"}}
		return looks
	}
	limited := Run{ID: "a", Engine: "one", Task: Task{Title: "Paint"}, State: RunFailed, Settled: true, Ended: now.Add(-2 * time.Hour), Limit: &UsedUp{Engine: "one", Until: now.Add(9 * time.Hour)}}
	since := Run{ID: "b", Engine: "one", Task: Task{Title: "Dig"}, State: RunFinished, Empty: true, Branch: "b", Ended: now.Add(-time.Hour)}
	for _, all := range [][]Run{{limited}, {limited, since}, {since, limited}} {
		needs.Work.Runs = func() ([]Run, error) { return all, nil }
		s := sit(t, needs)
		if len(all) == 1 {
			s.lastHas("Engine One limit used up until")
		} else {
			s.lastHas("58% left")
		}
	}
}

// A reply that a used-up limit ended is nothing to report; any other failure is.
func TestLimitOfReplyIsNoProblem(t *testing.T) {
	for _, limited := range []bool{true, false} {
		w, needs := joined()
		needs.Install.PrepareReport = func(string) (Report, error) { return Report{}, nil }
		needs.Install.SendReport = func(context.Context, string) Outcome { return Outcome{} }
		s := sit(t, needs)
		s.say(w, "dig")
		w.stream <- Event{Kind: Failed, Conversation: "c", Text: "It ended.", Limited: limited}
		close(w.stream)
		s.sees("[ New conversation ]")
		if got := strings.Contains(s.glass.text(), "Report this"); got == limited {
			t.Errorf("limited %v: %s", limited, s.glass.text())
		}
	}
}
