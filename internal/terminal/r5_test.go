package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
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

// Held messages go out in their order by one click.
func TestHeldMessagesGo(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	kept := make(chan []Queued, 1)
	kept <- []Queued{{ID: "a", Text: "first", Held: true}, {ID: "b", Text: "second", Held: true}}
	no := func(context.Context, string, string) error { return nil }
	three := func(context.Context, string, string, string) error { return nil }
	needs.Queue = Queue{Add: func(context.Context, Message) error { return nil }, Change: three, Move: three, Remove: no, SendNow: no,
		List: func(context.Context, string) ([]Queued, error) { k := <-kept; kept <- k; return k, nil },
		GoOn: func(_ context.Context, c string) error { <-kept; kept <- nil; did <- "go on " + c; return nil }}
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("Not sent yet")
	if n := strings.Count(s.glass.text(), "Send all"); n != 1 {
		t.Fatalf("%d buttons:\n%s", n, s.glass.text())
	}
	s.tap("[ Send all, one after the other ]")
	s.did(did, "go on c1")
	s.loses("Not sent yet")
}

// Going back makes a copy: its message stands in the box, and what stood there is
// set aside.
func TestGoBack(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 4)
	needs.OpenConversation = func(_ context.Context, id string) ([]Past, error) {
		if id == "copy" {
			return []Past{{FromUser: true, Text: "Plant beans", Turn: "n1"}, {Text: "Planted."}}, nil
		}
		return []Past{{FromUser: true, Text: "Plant beans", Turn: "t1"}, {Text: "Planted."},
			{FromUser: true, Text: "Now peas", Turn: "t2"}, {Text: "Peas too.", Facts: Facts{Engine: "one"}}}, nil
	}
	needs.CopyConversation = func(_ context.Context, id, before string) (Copied, error) {
		did <- id + "<" + before
		if before == "t2" {
			return Copied{ID: "copy", Text: "Now peas"}, nil
		}
		return Copied{ID: "copy"}, nil
	}
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("Peas too.")
	s.press("half a thought")
	s.sees("half a thought")
	s.tap("[ Actions ]", "  Go back to an earlier message")
	s.sees("  Plant beans")
	s.show("GO BACK")
	s.tap("  Now peas")
	s.did(did, "c1<t2")
	s.sees("[ + ] Now peas")
	s.sees("What was in the box is set aside")
	s.loses("Peas too.")
	s.sees("Planted.")
	s.tap("[ Send ]")
	if m := <-w.sent; m.Conversation != "copy" || m.Text != "Now peas" {
		t.Fatalf("sent %+v", m)
	}
	<-w.turn
	w.stream <- Event{Kind: TextPiece, Conversation: "copy", Turn: "n2", Text: "Again."}
	w.stream <- Event{Kind: Finished, Facts: Facts{Engine: "one"}}
	close(w.stream)
	s.tap("[ Details ]", "[ Go back to before this message ]") // a reply that came here knows its turn too
	s.did(did, "copy<n2")
	s.loses("Again.")
	s.tap("[ Conversations ]", "[ Change ]", "[ Go on in a copy ]")
	s.did(did, "c1<")
}

// What an option does stands under it, and a click on that chooses too.
func TestSettingsSayWhatAnOptionDoes(t *testing.T) {
	_, needs := joined()
	set := make(chan string, 4)
	needs.Settings = Settings{
		Set: func(_ context.Context, id, option string) error { set <- id + "=" + option; return nil },
		List: func(context.Context) ([]SettingGroup, error) {
			return []SettingGroup{{Heading: "Begin", Settings: []Setting{
				{ID: "m", Title: "Permissions", Kind: SettingChoice, Words: "Ask", Default: true, Parts: []SettingPart{{Title: "Engine One",
					Options: []SettingOption{{ID: "ask", Name: "Ask", Chosen: true}, {ID: "free", Name: "Free"}},
					About:   map[string]string{"free": "Asks for nothing at all."}}}},
				{ID: "k", Title: "Memory", Kind: SettingOnOff, Words: "On", Default: true, Parts: []SettingPart{{
					Options: []SettingOption{{ID: "on", Name: "On", Chosen: true}, {ID: "off", Name: "Off"}}, About: map[string]string{"on": "Water at dusk"}}}},
			}}}, nil
		},
	}
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Settings")
	s.sees("Water at dusk")
	s.tap("  Permissions")
	s.sees("Asks for nothing at all.")
	s.show("SETTINGS")
	s.tap("Asks for nothing at all.")
	s.did(set, "m=free")
}

// What can wait does not stand before the first message. A report can be kept, and
// still be sent; the earlier ones and what Marshal uses have pages.
func TestInstallPages(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	needs.Install = Install{
		FirstUse: func(context.Context) []Check {
			return []Check{{Name: "Your name in Git", Sentence: "Git does not know it.", CanWait: true}}
		},
		Inventory: func(context.Context) []InventoryLine {
			return []InventoryLine{{Name: "Git", Value: "2.50", From: "git --version"},
				{Name: "Node.js", Value: "18", Problem: "It is too old.", Button: &CheckButton{Label: "Get Node.js", Web: "https://example.org"}}}
		},
		PrepareReport: func(string) (Report, error) { return Report{ID: "r", Button: "Send it"}, nil },
		KeepReport: func(id string) Outcome {
			did <- "keep " + id
			return Outcome{Sentence: "Nothing was sent.", File: "/tmp/r.txt"}
		},
		SendReport: func(_ context.Context, id string) Outcome {
			did <- "send " + id
			return Outcome{Sentence: "It was sent.", Sent: true}
		},
		EarlierReports: func() []EarlierReport {
			return []EarlierReport{{About: "It broke", Sentence: "It arrived.", Sent: true}}
		},
	}
	s := sit(t, needs)
	s.sees("Ready")
	s.tap("[ Actions ]", "  Help and updates", "  Is everything ready here")
	s.sees("– Your name in Git, which can wait")
	s.tap("[ Close ]")
	s.loses("Your name in Git") // there is no card about it
	s.tap("[ Actions ]", "  Help and updates", "  What Marshal uses here")
	s.sees("Git: 2.50")
	s.sees("It is too old.")
	s.sees("[ Get Node.js ]")
	s.show("WHAT MARSHAL USES")
	s.tap("[ Close ]", "[ Actions ]", "  Help and updates", "  Earlier reports")
	s.sees("It arrived.")
	s.tap("[ Close ]", "[ Actions ]", "  Help and updates", "  Report a problem", "[ Next ]", "[ Keep it in a file and send nothing ]")
	s.did(did, "keep r")
	s.sees("It is kept in /tmp/r.txt")
	s.tap("[ Send it ]")
	s.did(did, "send r")
	s.sees("It was sent.")
	s.loses("[ Send it ]")
}

// Which memory goes is said before the click. A sentence of Marshal that comes while
// the window is open waits behind the first one.
func TestReplacesAndTold(t *testing.T) {
	_, needs := joined()
	told := make(chan string)
	needs.Told = func(context.Context) <-chan string { return told }
	needs.Notices = func(context.Context) []string { t.Error("asked for the notices too"); return nil }
	needs.Memory.Waiting = func() ([]Candidate, error) {
		return []Candidate{{ID: "n", Title: "Water at dawn", Body: "It is cooler.", Choices: []QuestionChoice{{ID: "keep", Label: "Keep"}},
			Replaces: &Remembered{Title: "Water at dusk", Body: "Never at noon."}}}, nil
	}
	s := sit(t, needs)
	s.sees("It takes the place of “Water at dusk”, which says: Never at noon.")
	s.show("REPLACES")
	told <- "Old text was removed."
	s.sees("Old text was removed.")
	told <- "The disk is full."
	s.sees("Good to know · 1 of 2")
	s.tap("[ All right ]")
	s.sees("The disk is full.")
	s.tap("[ All right ]")
	s.sees("[ Keep ]")
	close(told)
}

// A task waits for another one after a click, and keeps to the files that are
// written; the other half stays as it was.
func TestArrange(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	now := make(chan Arrangement, 1)
	now <- Arrangement{Task: "t2", Files: []string{"beds/"}, After: []string{"gone"}}
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Tasks:     func() ([]Task, error) { return []Task{{ID: "t1", Title: "Weed"}, {ID: "t2", Title: "Sow"}}, nil },
		Build:     func(context.Context, Task, Choice) <-chan Event { return nil },
		Arranged:  func() ([]Arrangement, error) { a := <-now; now <- a; return []Arrangement{a}, nil },
		Arrange: func(task string, after, files []string) error {
			<-now
			now <- Arrangement{Task: task, After: after, Files: files}
			did <- task + " after " + strings.Join(after, ",") + " files " + strings.Join(files, ",")
			return nil
		},
	}
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Functions", "  Build")
	s.sees("keeps to beds/")
	s.tap("[ Arrange the tasks ]", "  Sow", "  Weed")
	s.did(did, "t2 after gone,t1 files beds/")
	s.sees("● Weed")
	s.sees("after Weed · keeps to beds/")
	s.show("ARRANGE")
	s.press("\rtool.go")
	s.sees("tool.go")
	s.tap("[ Save the files ]")
	s.did(did, "t2 after gone,t1 files beds/,tool.go")
	s.sees("keeps to beds/, tool.go")
	s.tap("● Weed")
	s.did(did, "t2 after gone files beds/,tool.go")
}

func TestLookAtOneEngine(t *testing.T) {
	_, needs := joined()
	looked := make(chan string, 1)
	needs.EngineStates = func(context.Context) ([]EngineState, error) {
		return []EngineState{{ID: "one", Name: "Engine One", Usable: true, Sentence: "Ready."}, {ID: "two", Name: "Engine Two", Sentence: "Not looked at yet."}}, nil
	}
	needs.LookAtEngine = func(_ context.Context, id string) (EngineState, error) {
		looked <- id
		return EngineState{ID: "two", Name: "Engine Two", Usable: true, Sentence: "Signed in."}, nil
	}
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Engines and limits", "[ Look at Engine Two now ]")
	s.did(looked, "two")
	s.sees("Signed in.")
	s.sees("Ready.")
	s.loses("Not looked at yet.")
}

// How long a step took, the engine's own list, and why nothing comes just now.
func TestWhatTheEngineTells(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: ToDo, Steps: []ToDoStep{{"Measure", ActivityDone}, {"Dig", ActivityStarted}, {"Fill", 0}}}
	s.sees("To do: 1 of 3 done")
	s.sees("◦ Fill")
	w.stream <- Event{Kind: Activity, Title: "Run dig", State: ActivityStarted}
	w.stream <- Event{Kind: Quiet, Title: "Run dig", Took: 3 * time.Minute}
	s.sees("Nothing printed for 3 min, it may wait for somebody to type: Run dig")
	s.show("QUIET")
	w.stream <- Event{Kind: Activity, Title: "Run dig", State: ActivityDone, Took: 72 * time.Second}
	s.sees("✓ Run dig  1 min 12 s")
	s.loses("Nothing printed")
	w.stream <- Event{Kind: Retry, Text: "The engine is busy and tries again."}
	s.sees("The engine is busy and tries again.")
	w.stream <- Event{Kind: TextPiece, Text: "Dug."}
	s.loses("tries again")
	w.stream <- Event{Kind: Finished}
	close(w.stream)
	s.lastHas("Ready")
	s.sees("To do: 1 of 3 done") // it stays, and nothing is being done any more
	s.sees("◦ Dig")
}

func TestRunTellsTestsReviewAndMode(t *testing.T) {
	_, needs := joined()
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r1", Task: Task{Title: "Water"}, State: RunFinished, Branch: "b1", Mode: Permission{ID: "e", Name: "Accept edits"},
				ReviewWhy: "The review was stopped.",
				Check:     &TestRun{Command: "go test ./...", State: "not run", Why: "Go is missing.", Output: "no go here\n", Took: 2 * time.Second}}}, nil
		},
	}
	s := sit(t, needs)
	s.tap("[ A result waits for you ]")
	s.sees("Accept edits")
	s.sees("tests not run")
	s.sees("The last review did not come to its end. The review was stopped.")
	s.sees("They did not run.")
	s.sees("no go here")
	s.show("A RUN")
}

// No size breaks the new rows (glass panics on one that is too long), and few signs
// draw them too.
func TestSizesOfRound5(t *testing.T) {
	_, needs := joined()
	needs.SendAgain = func(context.Context, string, string) error { return nil }
	needs.Leave = needs.SendAgain
	long := strings.Repeat("宽 words ", 30)
	for _, cols := range []int{1, 9, 23, 30, 38, 51, 77, 100, 121} {
		for _, rows := range []int{1, 9, 10, 14, 30, 70} {
			for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
				frame(needs, cols, rows, func(w *window) {
					w.able = able
					w.addYou(w.main, long, nil, "")
					w.add(w.main, screen.Entry{Kind: screen.Step, Text: long, Note: long, State: screen.Done})
					w.sayCutOff(w.main, "t", true)
					w.paint()
					w.main.turn = &turn{began: true, hint: long, cancel: func() {}, todo: slices.Repeat([]ToDoStep{{long, ActivityDone}, {long, 0}}, 9)}
				})
			}
		}
	}
}
