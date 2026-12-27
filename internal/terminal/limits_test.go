package terminal

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rivo/uniseg"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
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

// Work at its limit offers no report of a problem, says when it is free again only while
// that is ahead, and an earlier try of it stands with the earlier versions.
func TestLimitOfWorkIsNoProblem(t *testing.T) {
	_, needs := joined()
	needs.Install.PrepareReport = func(string, string) (Report, error) { return Report{}, nil }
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
		needs.Install.PrepareReport = func(string, string) (Report, error) { return Report{}, nil }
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

// A worker that met a limit waits for the user, until another one goes on from it.
func TestLimitedWorkerWaits(t *testing.T) {
	_, needs := joined()
	limited := Run{ID: "a", Decision: "shown", Task: Task{Title: "Dig a pond"}, State: RunFailed, Branch: "b", Empty: true, Limit: &UsedUp{Engine: "one"}}
	var runs kept[[]Run]
	runs.set([]Run{limited})
	needs.Work.Runs = func() ([]Run, error) { return runs.get(), nil }
	did := make(chan string, 1)
	needs.Work.Accept = func(context.Context, string, string, string) (Delivery, error) { return Delivery{}, nil }
	needs.Work.Decline = func(_ context.Context, id, decision string) (Delivery, error) {
		if decision != "shown" {
			t.Error("wrong version")
		}
		declined := limited
		declined.State = RunDeclined
		runs.set([]Run{declined})
		did <- id
		return Delivery{Branch: "marshal/raw-name"}, nil
	}
	s := sit(t, needs)
	s.tap("[ A worker met a limit ]")
	s.sees("A limit of Engine One is used up.")
	runs.set([]Run{limited, {ID: "n", From: "a", State: RunRunning, Task: limited.Task}})
	s.post((*window).lookAround)
	s.loses("[ A worker met a limit ]")
	s.sees("A worker goes on with it now.")
	s.loses("[ Put it aside ]")
	runs.set([]Run{limited})
	s.post((*window).lookAround)
	s.tap("[ Put it aside ]")
	s.did(did, "a")
	s.sees("The work is put aside.")
	s.loses("[ A worker met a limit ]")
	if text := s.glass.text(); strings.Contains(text, "raw-name") {
		t.Fatal(text)
	}
}

// The last line asks again as soon as the list knows better than it does.
func TestUsedUpLimitIsAskedAgain(t *testing.T) {
	_, needs := joined()
	var asked kept[int]
	needs.Limits = func(context.Context) string {
		asked.set(asked.get() + 1)
		if asked.get() == 1 {
			return "Engine One 5h 0% left"
		}
		return "Engine One 5h 58% left"
	}
	needs.LimitList = func(context.Context) ([]Limit, error) {
		return []Limit{{Engine: "Engine One", Name: "5h limit", Used: 42}}, nil
	}
	needs.Settings.Look = func(context.Context) <-chan Look {
		looks := make(chan Look, 1)
		looks <- Look{StatusLine: []string{"engine", "turn", "limits"}}
		return looks
	}
	s := sit(t, needs)
	s.lastHas("5h 0% left")
	s.lastHas("5h 58% left")
}

func TestSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{
		71 * time.Hour: "2 days 23 h", 72*time.Hour + time.Minute: "3 days", 47 * time.Hour: "47 h 0 min", time.Second: "1 min",
	} {
		if got := span(d); got != want {
			t.Errorf("%v is %q, not %q", d, got, want)
		}
	}
}

// An engine that tells no limits says so in one sentence. Without that, nothing untrue is
// promised.
func TestLimitsThatAreNotTold(t *testing.T) {
	for _, why := range []string{"Antigravity does not tell its limits.", ""} {
		_, needs := joined()
		asked := make(chan string, 8)
		needs.LimitList = func(context.Context) ([]Limit, error) { asked <- "limits"; return nil, nil }
		needs.EngineStates = func(context.Context) ([]EngineState, error) {
			asked <- "states"
			return []EngineState{{ID: "antigravity", Name: "Antigravity", Usable: true, Sentence: "Ready.", NoLimits: why}, {ID: "codex", Name: "Codex", Sentence: "Not installed.", NoLimits: "Not asked yet."}}, nil
		}
		s := sit(t, needs)
		s.tap("[ Actions ]", "  Engines and limits")
		s.did(asked, "limits")
		s.did(asked, "states")
		if s.sees("Ready."); why == "" {
			s.sees("No engine has told its limits. Some tell them")
			continue
		}
		s.sees(why)
		if text := s.glass.text(); strings.Contains(text, "never do") || strings.Contains(text, "Not asked yet") {
			t.Fatal(text)
		}
	}
}

// A worker that met a limit can wait for its end, or go on with another account or engine.
func TestWorkerAtALimit(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	until := time.Date(2026, 1, 5, 16, 30, 0, 0, time.Local)
	stream := make(chan Event)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Build:     func(context.Context, Task, Choice) <-chan Event { return stream },
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r1", Task: Task{Title: "Water"}, Engine: "one", State: RunFailed, Branch: "b1", Why: "The limit is reached.", Mode: Permission{ID: "ask", Name: "Ask first"},
				Limit: &UsedUp{Until: until, Engine: "one"}}}, nil
		},
		GoOn: func(_ context.Context, run string, c Choice) <-chan Event {
			did <- run + " with " + c.EngineID
			return nil
		},
		Accounts: func(run string) []Account { return []Account{{ID: "a2", Name: "ann@example.org"}} },
		GoOnWith: func(_ context.Context, run, account string) <-chan Event {
			did <- run + " on " + account
			return nil
		},
		GoOnAt: func(_ context.Context, run string, at time.Time) <-chan Event {
			did <- run + " at " + at.Format("15:04:05")
			return nil
		},
	}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.press("water")
	s.tap("[ Give it to a worker ]")
	stream <- Event{Kind: Failed, Job: "r1", Text: "The limit is reached.", Limit: &UsedUp{Until: until, Engine: "one"}}
	close(stream)
	s.tap("[ Wait for the limit, or go on with another engine ]")
	s.sees("A limit of Engine One is used up. It is free again at 16:30.")
	s.show("LIMIT")
	if strings.Count(s.glass.text(), "Go on with Engine One") != 1 {
		t.Fatal("the account without room is offered")
	}
	s.tap("[ Go on with Engine Two ]")
	s.did(did, "r1 with two")
	s.menu("Functions")
	s.tap("  All workers", "  Water", "[ Wait until 16:30, then go on with Engine One ]")
	s.did(did, "r1 at 16:30:05")
	s.menu("Functions")
	s.tap("  All workers", "  Water", "[ Go on with Engine One, account ann@example.org · Ask first ]")
	s.did(did, "r1 on a2")
}

// A limit is never cut in the middle, and the one that runs out first goes last.
func TestLimitsInTheLastLine(t *testing.T) {
	const both = "Codex 5h limit 99% left · Codex Weekly limit 5% left"
	for _, c := range []struct {
		cols       int
		has, hasNo string
	}{{160, both, "…"}, {120, "· Codex Weekly 5% left · 5h 99% left  ", "…"}, {105, "· Codex Weekly 5% left  ", "99%"}, {80, "context 7%  ", "Codex W"}} {
		status := screen.Status{Web: screen.Button{ID: "w", Label: "Open in browser"}, Parts: []screen.Part{{Text: "demo"},
			{Text: "Codex 6.3 Astra Low", Keep: true}, {Text: "Read-only"}, {Text: "Ready", Main: true}, {Text: "context 7%"},
			{Text: both, Shorter: shorterLimits(both)}}}
		f := (&screen.Screen{}).Paint(screen.View{Cols: c.cols, Rows: 30, Status: status, Writing: screen.Writing{Rows: []string{""}}})
		line := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(f.Painted[len(f.Painted)-1], "")
		if !strings.Contains(line, c.has) || strings.Contains(line, c.hasNo) || uniseg.StringWidth(line) > c.cols {
			t.Errorf("%d cells: %q", c.cols, line)
		}
	}
	if got := shorterLimits("Claude Code 5h limit 80% left · Codex Weekly limit 9% left · Codex 5h limit 50% left"); got[0] != "Codex Weekly 9% left · 5h 50% left · Claude Code 5h 80% left" {
		t.Errorf("three limits are %q", got)
	}
	if got := shorterLimits("all is well"); got == nil || len(got) > 0 {
		t.Errorf("other words became %q", got)
	}
}

// A limit that is free again goes from the last line without a reply here.
func TestOldLimitGoes(t *testing.T) {
	_, needs := joined()
	var mu sync.Mutex
	left := "Engine One 5h 0% left"
	needs.Limits = func(context.Context) string { mu.Lock(); defer mu.Unlock(); return left }
	needs.Settings.Look = func(context.Context) <-chan Look {
		looks := make(chan Look, 1)
		looks <- Look{StatusLine: []string{"engine", "turn", "limits"}}
		return looks
	}
	s := sit(t, needs)
	s.lastHas("5h 0% left")
	mu.Lock()
	left = ""
	mu.Unlock()
	s.post(func(w *window) { w.watchLimits(5 * time.Millisecond) })
	s.until("lose the old limit", func() bool { return !strings.Contains(s.last(), "0% left") })
}

const usedUp = "The usage limit of your account is reached. It is free again at 18:34."

// The button at a used-up limit says Stop, and its sentence stands there once, also when
// the conversation is opened again.
func TestLimitIsSaidOnce(t *testing.T) {
	w, needs := joined()
	needs.AnswerWith = func(context.Context, string, string, string, string) error { return nil }
	card := usedUp + "\nWhat should happen with your message?"
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: Question, Conversation: "c", QuestionID: "q", Text: card, Choices: []QuestionChoice{{ID: "now", Label: "Try again now"}, {ID: "stop", Label: "Stop", No: true}}}
	s.sees("[ Stop, and say why ]")
	w.stream <- Event{Kind: Answered, QuestionID: "q", Answer: "stop"}
	s.sees("→ Stop")
	w.stream <- Event{Kind: Failed, Text: usedUp}
	close(w.stream)
	s.lastHas("Ready")
	if text := s.glass.text(); strings.Count(text, "is reached") != 1 {
		t.Fatal(text)
	}
	text := frame(needs, 100, 30, func(w *window) {
		w.show("c2", []Past{{FromUser: true, Text: "dig"}, {Pieces: []PastPiece{{Question: &PastQuestion{Text: card, Answer: "Stop", No: true}}}, Failure: usedUp}})
	})
	if strings.Count(text, "is reached") != 1 {
		t.Fatal(text)
	}
	text = frame(needs, 100, 30, func(w *window) {
		w.show("c2", []Past{{FromUser: true, Text: "dig"}, {Pieces: []PastPiece{{Question: &PastQuestion{Text: "May I?", Answer: "No", No: true}}}, Failure: usedUp}})
	})
	if strings.Count(text, "is reached") != 1 {
		t.Fatalf("another sentence is lost:\n%s", text)
	}
}

func TestWorkerWithoutItsAccount(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 1)
	needs.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "r", Engine: "one", State: RunFailed, Branch: "b", AccountGone: true}}, nil
	}
	needs.Work.Accounts = func(string) []Account { return []Account{{ID: "a", Name: "Other"}} }
	needs.Work.GoOnWith = func(_ context.Context, run, account string) <-chan Event {
		did <- run + account
		return nil
	}
	s := sit(t, needs)
	s.sees("Ready")
	s.post(func(w *window) { w.openRun("r", w.closePage) })
	s.sees("The chosen account is no longer available.")
	s.tap("[ Go on with Engine One, account Other ]")
	s.did(did, "ra")
}

func TestMissingAccountCallsFromWorker(t *testing.T) {
	_, needs := joined()
	stream := make(chan Event)
	needs.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "r", Engine: "one", State: RunFailed, Branch: "b", AccountGone: true}}, nil
	}
	needs.Work.Accounts = func(string) []Account { return []Account{{ID: "a", Name: "Other"}} }
	needs.Work.GoOnWith = func(context.Context, string, string) <-chan Event { return nil }
	s := sit(t, needs)
	s.tap("[ A worker needs another account ]")
	s.sees("needs another account")
	s.sees("[ Go on with Engine One, account Other ]")
	s.post(func(w *window) {
		w.beginJob(job{what: "build", title: "Water"}, "Water", nil, func(context.Context) <-chan Event { return stream })
	})
	stream <- Event{Kind: Failed, Job: "r", Text: "The account is gone.", AccountGone: true}
	close(stream)
	s.sees("[ Choose another account ]")
	if !s.within(func(w *window) bool { return w.at.job != nil && w.at.job.accountGone }) {
		t.Fatal("the worker lost the reason it stopped")
	}
	s.tap("[ Choose another account ]")
	s.sees("[ Go on with Engine One, account Other ]")
}
