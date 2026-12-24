package terminal

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// tap clicks as a user does who has looked first: what was still coming has come,
// and then time has passed.
func (s *seat) tap(labels ...string) {
	s.t.Helper()
	for _, label := range labels {
		s.sees(label)
		time.Sleep(40 * time.Millisecond)
		s.pass(time.Second)
		s.click(label)
	}
}

func (s *seat) did(from chan string, want string) {
	s.t.Helper()
	select {
	case got := <-from:
		if got != want {
			s.t.Fatalf("did %q, not %q", got, want)
		}
	case <-time.After(5 * time.Second):
		s.t.Fatalf("did not do %q:\n%s", want, s.glass.text())
	}
}

func (s *seat) wrote(what string) {
	s.t.Helper()
	s.until("write "+what, func() bool {
		s.glass.mu.Lock()
		defer s.glass.mu.Unlock()
		return strings.Contains(s.glass.all.String(), what)
	})
}

// Quit asks while a reply is coming, "Stay" stays, and a worker of another
// Marshal is no reason to ask.
func TestQuitAsks(t *testing.T) {
	w, needs := joined()
	needs.Work.Runs = func() ([]Run, error) { return []Run{{ID: "far", State: RunRunning}}, nil }
	needs.Work.Watch = func(context.Context, string) (<-chan Event, bool) { return nil, false }
	s := sit(t, needs)
	s.say(w, "hello")
	s.tap("[ Quit ]")
	s.sees("1 reply is still coming.")
	s.show("QUIT")
	s.click("[ Quit ]") // the second half of a double click
	s.tap("[ Stay ]")
	s.loses("Quit Marshal?")
	w.stream <- Event{Kind: Finished, Facts: Facts{Engine: "one"}}
	close(w.stream)
	s.sees("Ready")
	s.tap("[ Quit ]")
	<-s.left
}

// Ctrl+C asks too where there is nothing to stop, and leaves the second time.
func TestInterruptAsks(t *testing.T) {
	_, needs := joined()
	needs.Work.Runs = func() ([]Run, error) { return []Run{{ID: "b", State: RunRunning}}, nil }
	s := sit(t, needs)
	s.sees("Ready")
	s.press("\x03")
	s.sees("1 piece of work is still being done.")
	s.press("\x03")
	<-s.left
}

// What is written during a reply waits, can be changed, moved and taken out, and
// goes out by itself after a good end.
func TestMessagesWait(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "first")
	for _, text := range []string{"second", "third", "fourth"} {
		s.press(text)
		s.sees("[ + ] " + text)
		s.press("\r")
		s.sees("  " + text)
	}
	s.show("WAITING")
	w.stream <- Event{Kind: TextPiece, Conversation: "c5", Text: "Hm."}
	s.sees("Hm.")
	s.tap("[ Earlier ]") // the third one goes before the second
	s.tap("[ Change ]")
	s.sees("A message that waits")
	s.press("!")
	s.tap("[ Save it ]")
	s.sees("third!")
	old := w.stream
	w.stream = make(chan Event)
	old <- Event{Kind: Finished, Conversation: "c5"}
	close(old)
	if m := <-w.sent; m.Text != "third!" || m.Conversation != "c5" {
		t.Fatalf("sent %+v", m)
	}
	<-w.turn
	s.sees("[ Stop ]")
	s.tap("[ Take it out ]")
	s.loses("  second")
	s.tap("[ Stop ]") // after a stop nothing goes out by itself
	close(w.stream)
	s.sees("Not sent yet")
	w.stream = make(chan Event)
	s.tap("[ Send now ]")
	if m := <-w.sent; m.Text != "fourth" {
		t.Fatalf("sent %+v", m)
	}
	<-w.turn
	close(w.stream)
}

// Somebody else keeps what waits: the window only shows it and passes clicks on.
func TestQueueElsewhere(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 8)
	kept := make(chan []Queued, 1)
	kept <- nil
	needs.Queue = Queue{
		Change: func(context.Context, string, string, string) error { return nil },
		Move:   func(context.Context, string, string, string) error { return nil },
		Remove: func(context.Context, string, string) error { return nil },
		List:   func(context.Context, string) ([]Queued, error) { k := <-kept; kept <- k; return k, nil },
		Add: func(_ context.Context, m Message) error {
			kept <- append(<-kept, Queued{ID: m.Text, Text: m.Text})
			did <- m.Conversation + "+" + m.Text
			return nil
		},
		SendNow: func(_ context.Context, c, id string) error { <-kept; kept <- nil; did <- c + "!" + id; return nil },
	}
	needs.StopReply = func(_ context.Context, id string) error { did <- "stop " + id; return nil }
	s := sit(t, needs)
	s.say(w, "first")
	s.press("early")
	s.sees(" early")
	s.press("\r")
	s.sees("Waits for the end")
	w.stream <- Event{Kind: TextPiece, Conversation: "c5", Text: "Hm."}
	s.did(did, "c5+early") // as soon as the conversation has a name
	s.tap("[ Send now ]")
	s.did(did, "c5!early")
	s.loses("Waits for the end")
	w.stream <- Event{Kind: AddedMessage, Text: "early"}
	w.stream <- Event{Kind: TextPiece, Text: "Seen."}
	s.sees("▌ early")
	s.sees("Seen.")
	s.tap("[ Stop ]") // it is said, and not only the context ended
	s.did(did, "stop c5")
	close(w.stream)
}

func TestMemoryPage(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 8)
	all := make(chan []Remembered, 1)
	all <- []Remembered{{ID: "m1", Title: "Water at dusk", Body: "Never at noon.", Kind: "decision", By: "Claude"}}
	needs.Memory = Memory{
		Waiting: func() ([]Candidate, error) {
			return []Candidate{{ID: "w", Title: "Use the hose", Body: "It is long.", Kind: "fact", Choices: []QuestionChoice{{ID: "keep", Label: "Keep"}}}}, nil
		},
		Choose: func(id, choice string) error { did <- id + choice; return nil },
		Search: func(text string) ([]Remembered, error) {
			now := <-all
			all <- now
			if len(now) > 0 && strings.Contains(now[0].Title, text) {
				return now, nil
			}
			return nil, nil
		},
		Add:    func(title, body, kind string) error { did <- title + "|" + body + "|" + kind; return nil },
		Edit:   func(id, title, body, kind string) error { did <- id + title + "|" + body + "|" + kind; return nil },
		Delete: func(id string) error { <-all; all <- nil; did <- "forget " + id; return nil },
	}
	s := sit(t, needs)
	s.sees("Remember this fact?")
	s.tap("[ Actions ]", "  Memory")
	s.sees("Water at dusk")
	s.show("MEMORY")
	s.press("xyz")
	s.sees("Nothing found.")
	s.press("\x7f\x7f\x7f")
	s.tap("  Use the hose", "[ Keep ]")
	s.did(did, "wkeep")
	s.tap("[ Write one down ]", "Preference")
	s.press("Short words\rNo long ones.")
	s.tap("[ Remember it ]")
	s.did(did, "Short words|No long ones.|preference")
	s.tap("  Water at dusk")
	s.sees("Never at noon.")
	s.sees("from Claude")
	s.tap("[ Change it ]")
	s.press("!")
	s.tap("[ Remember it ]")
	s.did(did, "m1Water at dusk|Never at noon.!|decision")
	s.tap("  Water at dusk", "[ Forget it ]", "[ Yes, forget it ]")
	s.did(did, "forget m1")
	s.sees("Nothing is remembered yet.")
}

func TestConversationsChange(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 8)
	needs.RenameConversation = func(_ context.Context, id, title string) error { did <- id + "=" + title; return nil }
	needs.DeleteConversation = func(_ context.Context, id string) error { did <- "delete " + id; return nil }
	needs.PinConversation = func(_ context.Context, id string, on bool) error { did <- "pin " + id; return nil }
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.did(w.opened, "c1")
	s.sees("Which date is wrong?")
	s.tap("[ Conversations ]")
	s.show("CONVERSATIONS WITH BUTTONS")
	s.tap("[ Change ]")
	s.press(" again")
	s.tap("[ Save the name ]")
	s.did(did, "c1=Name the project's parts again")
	s.tap("[ Change ]", "[ Keep it at the top ]")
	s.did(did, "pin c1")
	s.tap("[ Change ]", "[ Delete it ]", "[ Yes, delete it ]")
	s.did(did, "delete c1")
	s.loses("Which date is wrong?") // it was on the screen
}

// A reply can be copied, its details opened with what a command printed, and a
// word in it found.
func TestRepliesCopyDetailsFind(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "count them")
	w.stream <- Event{Kind: Activity, Title: "Run wc", State: ActivityStarted}
	w.stream <- Event{Kind: Activity, Title: "Run wc", State: ActivityStarted, Output: "one"}
	w.stream <- Event{Kind: Activity, Title: "Run wc", State: ActivityFailed, Output: "one\ntwo\nthree\nfour\nfive\n"}
	s.sees("[ Show 2 more lines ]")
	s.loses("    two")
	w.stream <- Event{Kind: TextPiece, Text: "There are **five** beds."}
	w.stream <- Event{Kind: Finished, Facts: Facts{Engine: "one", TokensOut: 50, Took: 2 * time.Second}}
	close(w.stream)
	s.sees("[ Details ]")
	s.show("A REPLY WITH BUTTONS")
	s.tap("[ Show 2 more lines ]")
	s.sees("    two")
	s.tap("[ Copy ]")
	s.wrote("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("There are **five** beds.")) + "\a")
	s.tap("[ Details ]")
	s.sees("What it did")
	s.show("DETAILS")
	s.tap("[ Write your message again ]")
	s.sees("[ + ] count them")
	s.tap("[ Actions ]", "  Find in this conversation")
	s.press("BEDS")
	s.sees("Marshal  14:02")
	s.show("FIND")
	s.tap("  There are **five** beds.")
	s.loses("Find in this")
}

// A result that waits has a button until it is decided. It goes back with the
// findings, to another engine; tasks go by one click; a worker can be told.
func TestMoreWorkOnAResult(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 8)
	streams := make(chan chan Event, 4)
	stream := func(what string, c Choice) <-chan Event {
		did <- what + " " + c.EngineID + "/" + c.ModelID
		one := make(chan Event)
		streams <- one
		return one
	}
	tasks := make(chan []Task, 1)
	tasks <- []Task{{ID: "t1", Title: "Weed"}}
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Tasks:     func() ([]Task, error) { l := <-tasks; tasks <- l; return l, nil },
		Build:     func(_ context.Context, t Task, c Choice) <-chan Event { return stream("build "+t.Do, c) },
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r1", Task: Task{Title: "Water"}, State: RunFinished, Branch: "b1", Files: 2, Added: 5, Removed: 1, TokensOut: 1200,
				Review: &Review{Findings: []Finding{{Place: "a.go:3", Wrong: "It leaks."}}}}}, nil
		},
		Review:     func(_ context.Context, _ string, c Choice) <-chan Event { return stream("review", c) },
		Return:     func(_ context.Context, run, words string, c Choice) <-chan Event { return stream(run+": "+words, c) },
		Tell:       func(_ context.Context, run, words string) error { did <- run + " < " + words; return nil },
		RemoveTask: func(id string) error { <-tasks; tasks <- nil; did <- "remove " + id; return nil },
		StopJob:    func(job string) { did <- "stop " + job },
		Usual:      func(what string) Choice { return Choice{EngineID: "one", ModelID: "small"} },
	}
	s := sit(t, needs)
	s.tap("[ A result waits for you ]")
	s.sees("2 files changed, +5 −1 · 1,200 tokens out")
	s.show("A RESULT")
	s.tap("Engine One Small", "  Swift", "[ Send it back with a word ]")
	s.sees("The reviewer's findings go along")
	s.press("Less water.")
	s.show("SEND IT BACK")
	s.tap("[ Send it back ]")
	s.did(did, "r1: Less water.\n\nA reviewer found:\n- a.go:3 It leaks. two/swift")
	one := <-streams
	one <- Event{Kind: Thinking, Job: "r1", On: true}
	s.tap("[ Write to the worker ]")
	s.press("Use the can.")
	s.tap("[ Send it ]")
	s.did(did, "r1 < Use the can.")
	s.sees("▌ Use the can.")
	s.tap("[ Actions ]", "  Functions")
	s.tap("  Build")
	s.sees("Engine One Small") // the choice from before was for that work only
	s.tap("[ Remove ]")
	s.did(did, "remove t1")
	s.loses("Weed")
	s.press("Dig")
	s.tap("[ Give it to a worker ]")
	s.did(did, "build Dig one/small")
	two := <-streams
	two <- Event{Kind: Thinking, Job: "r2", On: true}
	s.tap("[ Actions ]", "  Functions")
	s.tap("[ Stop all work ]")
	for range 2 {
		<-did
	}
	close(one)
	close(two)
}

func TestFirstUseShowsEveryWay(t *testing.T) {
	w, needs := joined()
	needs.Install.FirstUse = func(context.Context) []Check {
		return []Check{{Name: "Git", Sentence: "Git is missing.", Button: &CheckButton{Label: "Get Git", Web: "https://example.org/git"}},
			{Name: "An engine", Sentence: "One of these is enough.", Ways: []Check{
				{Name: "One", Button: &CheckButton{Label: "Get One", Web: "https://example.org/one"}},
				{Name: "Two", Button: &CheckButton{Label: "Sign in to Two", Web: "https://example.org/two"}}}}}
	}
	s := sit(t, needs)
	s.sees("[ Get Git ]")
	s.sees("[ Get One ]")
	s.show("FIRST USE")
	s.tap("[ Sign in to Two ]")
	s.did(w.browser, "https://example.org/two")
}

func TestReportFromTheError(t *testing.T) {
	w, needs := joined()
	reported := make(chan string, 1)
	needs.Install.PrepareReport = func(words string) (Report, error) { reported <- words; return Report{}, nil }
	needs.Install.SendReport = func(context.Context, string) Outcome { return Outcome{} }
	s := sit(t, needs)
	s.say(w, "hello")
	w.stream <- Event{Kind: Failed, Text: "The engine broke off."}
	close(w.stream)
	s.tap("[ Report this ]")
	s.sees("▌ The engine broke off.")
	s.tap("[ Next ]")
	s.did(reported, "The engine broke off.")
}

// Work goes on from a stopped run, with another worker after a refused merge, and
// the tasks are split anew. What is too much on this computer is said before.
func TestWorkGoesOn(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 8)
	stream := func(what string) <-chan Event {
		did <- what
		one := make(chan Event)
		close(one)
		return one
	}
	needs.Computer = func(context.Context) ([]Reading, error) {
		return []Reading{{Name: "Disk", Value: "full", Warning: "The disk is almost full."}}, nil
	}
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Tasks:     func() ([]Task, error) { return []Task{{ID: "t1", Title: "Weed"}}, nil },
		Build:     func(context.Context, Task, Choice) <-chan Event { return stream("build") },
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r1", Task: Task{Title: "Water"}, State: RunStopped, Branch: "b1"},
				{ID: "r2", Task: Task{Title: "Rake"}, State: RunFinished, Branch: "b2", Conflict: true},
				{ID: "r3", Task: Task{Title: "Sow"}, State: RunFinished, Branch: "b3", GoneOn: true},
				{ID: "r4", Task: Task{Title: "Look"}, State: RunFinished, Branch: "b4", Empty: true}}, nil
		},
		GoOn:   func(_ context.Context, run string, _ Choice) <-chan Event { return stream("go on " + run) },
		Mend:   func(_ context.Context, run string, _ Choice) <-chan Event { return stream("mend " + run) },
		Replan: func(_ context.Context, words string, _ Choice) <-chan Event { return stream("replan " + words) },
		Sources: func(context.Context) ([]Source, error) {
			return []Source{{ID: "folder", Name: "Not committed yet"}}, nil
		},
		Changes:       func(context.Context, string) (Diff, error) { return Diff{Files: []Changed{{Path: "a.txt"}}}, nil },
		ReviewChanges: func(_ context.Context, source string, _ Choice) <-chan Event { return stream("review " + source) },
	}
	s := sit(t, needs)
	s.tap("[ A result waits for you ]") // one: not what has gone on or is empty
	s.sees("Rake")
	s.tap("[ Let a worker mend the merge ]")
	s.did(did, "mend r2")
	s.sees("Bring both changes together: Rake")
	s.tap("[ Actions ]", "  Functions", "  All workers", "  Water", "[ Let it go on from there ]")
	s.did(did, "go on r1")
	s.tap("[ Actions ]", "  Functions", "  Build")
	s.sees("The disk is almost full.")
	s.tap("[ Split it differently ]")
	s.press("By beds.")
	s.tap("[ Split it anew ]")
	s.did(did, "replan By beds.")
	s.tap("[ Actions ]", "  Functions", "  What has changed", "  Not committed yet")
	s.sees("a.txt")
	s.tap("[ Let fresh eyes look at it ]")
	s.did(did, "review folder")
}

// A message that could not be handed over would be lost, so Quit asks.
func TestQuitAsksForWhatWasNotKept(t *testing.T) {
	w, needs := joined()
	no := func(context.Context, string, string) error { return nil }
	needs.Queue = Queue{List: func(context.Context, string) ([]Queued, error) { return nil, nil },
		Add:    func(context.Context, Message) error { return errors.New("no room") },
		Change: func(context.Context, string, string, string) error { return nil },
		Move:   func(context.Context, string, string, string) error { return nil }, Remove: no, SendNow: no}
	s := sit(t, needs)
	s.say(w, "first")
	w.stream <- Event{Kind: TextPiece, Conversation: "c5", Text: "Hm."}
	s.sees("Hm.")
	s.press("keep me")
	s.sees("[ + ] keep me")
	s.press("\r")
	s.sees("It waits in this window only.")
	s.tap("[ Stop ]")
	close(w.stream)
	s.sees("Not sent yet")
	s.tap("[ Quit ]")
	s.sees("1 message has not been sent yet and would be lost.")
}

// How the engines stand, what is left, this computer, a sign-in, and the journal.
func TestStatesAndActivity(t *testing.T) {
	_, needs := joined()
	needs.EngineStates = func(context.Context) ([]EngineState, error) {
		return []EngineState{{ID: "one", Name: "Engine One", Usable: true, Sentence: "Ready.", Account: "a…@example.org, Pro"},
			{ID: "two", Name: "Engine Two", Sentence: "Nobody is signed in.", SignedOut: true}}, nil
	}
	needs.LimitList = func(context.Context) ([]Limit, error) {
		return []Limit{{Engine: "Engine One", Name: "5h limit", Used: 42, Resets: time.Date(2026, 1, 5, 16, 30, 0, 0, time.Local)}}, nil
	}
	needs.Computer = func(context.Context) ([]Reading, error) {
		return []Reading{{Name: "Memory", Value: "1 of 16 GB free", Warning: "This computer is short of memory."}}, nil
	}
	needs.SignIn = func(_ context.Context, engine string) <-chan StepLine {
		out := make(chan StepLine, 2)
		out <- StepLine{Line: "Open the page for " + engine + ".", Web: "https://example.org"}
		out <- StepLine{Line: "You are signed in.", Done: true}
		close(out)
		return out
	}
	needs.Journal = func(context.Context, int) ([]JournalLine, error) {
		return []JournalLine{{Text: "A turn started."}, {Text: "The turn finished."}}, nil
	}
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Engines and limits")
	s.sees("██████░░░░  58% left of the 5h limit, full again in 2 h 27 min")
	s.sees("This computer is short of memory.")
	s.show("ENGINES AND LIMITS")
	s.tap("[ Sign in to Engine Two ]")
	s.sees("You are signed in.")
	s.tap("[ Close ]", "[ Actions ]", "  Activity")
	s.sees("The turn finished.")
	s.show("ACTIVITY")
}

// The box: a file after an @, a long paste, a picture, a text set aside, what the
// engine offers.
func TestMessageBox(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"deep/er/garden.go", "other.txt", "node_modules/garden.js", "a b.png"} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o700), os.WriteFile(filepath.Join(folder, name), nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	w, needs := joined()
	needs.Project = func(context.Context) Project { return Project{"garden", folder} }
	needs.EngineFunctions = func(context.Context, string) ([]EngineFunction, error) {
		return []EngineFunction{{Name: "Shorten its memory", Text: "/compact"}}, nil
	}
	s := sit(t, needs)
	s.sees("Engine One")
	s.sees(filepath.Base(folder))
	s.press("mail a@b and @")
	s.sees("A file of this project")
	s.press("garden")
	s.sees("deep/er/garden.go")
	s.loses("node_modules")
	s.tap("  deep/er/garden.go")
	s.sees("mail a@b and @deep/er/garden.go")
	s.sees("[ garden.go × ]")
	s.press("@no such") // no file: it was only text
	s.sees("@no such")
	s.loses("A file of this project")
	s.press("\x1b[200~" + strings.ReplaceAll(filepath.Join(folder, "a b.png"), " ", "\\ ") + "\x1b[201~")
	s.sees("[ a b.png × ]")
	s.press("\x1b[200~" + strings.Repeat("a line\r", 40) + "\x1b[201~")
	s.sees("[ Pasted, 40 lines ]")
	s.show("THE BOX")
	s.tap("[ + ]", "Set this text aside")
	s.loses("Pasted")
	s.tap("[ + ]", "What Engine One can do", "  Shorten its memory")
	if m := <-w.sent; m.Text != "/compact" {
		t.Fatalf("sent %q", m.Text)
	}
	<-w.turn
	close(w.stream)
	s.sees("Ready")
	w.stream = make(chan Event)
	s.tap("[ + ]", "Take back: mail")
	s.sees("[ Pasted, 40 lines ]")
	s.tap("[ Send ]")
	m := <-w.sent
	<-w.turn
	if len(m.Files) != 2 || !strings.HasPrefix(m.Text, "mail a@b and @deep/er/garden.go @no such\n\na line\n") {
		t.Fatalf("sent %q with %v", m.Text, m.Files)
	}
	close(w.stream)
	s.sees("Ready")
	s.tap("[ + ]", "An earlier message")
	s.tap("  /compact")
	s.sees("[ + ] /compact")
	s.press(" @garden")
	s.sees("Find: garden")
	s.tap("[ Send ]") // the list lies over everything, so this only closes it
	s.loses("Find: garden")
	s.sees("[ + ] /compact @garden")
	s.glass.mu.Lock()
	s.glass.cells = newGlass(160, 40).cells
	s.glass.mu.Unlock()
	s.device.Resize(160, 40)
	s.press(" @other")
	s.sees("Find: other")
	s.tap("[ Beside ]")
	s.sees("[ Below ]")
	w.stream = make(chan Event)
	s.tap("[ Send ]") // here it sends, with what was typed after the @
	if m := <-w.sent; m.Text != "/compact @garden @other" {
		t.Fatalf("sent %q", m.Text)
	}
	<-w.turn
	close(w.stream)
}

// Actions is searched by plain words, also by others than those on the entry.
func TestActionsSearch(t *testing.T) {
	_, needs := joined()
	s := sit(t, needs)
	s.sees("Ready")
	s.tap("[ Actions ]")
	s.sees("  Settings")
	s.press("theme")
	s.loses("  New conversation")
	s.sees("  Settings")
	s.press("zz")
	s.sees("Nothing found. Try another word.")
}

// A no can carry words.
func TestNoWithWords(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 1)
	needs.AnswerWith = func(_ context.Context, c, q, choice, words string) error { did <- c + q + choice + words; return nil }
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: Question, Conversation: "c", QuestionID: "q", Text: "May I?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "Not now", No: true}}}
	s.tap("[ Not now, and say why ]")
	s.press("It rains.")
	s.sees("It rains.")
	s.press("\r")
	s.did(did, "cqnIt rains.")
	s.sees("→ Not now")
	close(w.stream)
}

// Who looks elsewhere is called once; who is here is not.
func TestCalled(t *testing.T) {
	w, needs := joined()
	called := make(chan string, 4)
	needs.Notify = func(_ context.Context, text string) error { called <- text; return errors.New("no notices here") }
	s := sit(t, needs)
	s.say(w, "dig")
	s.press("\x1b[I")
	w.stream <- Event{Kind: Question, QuestionID: "q", Text: "May I?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}}
	s.sees("[ Yes ]")
	s.press("\x1b[O")
	time.Sleep(40 * time.Millisecond)                               // nothing on the screen tells that this has come
	w.stream <- Event{Kind: Answered, QuestionID: "q", Answer: "y"} // in another window
	w.stream <- Event{Kind: Finished}
	close(w.stream)
	s.did(called, "Marshal is done.")
	s.wrote("\a")
	if len(called) > 0 {
		t.Fatal("called for nothing")
	}
}

// On a wide screen a page stands beside the conversation, and one can write on.
func TestPageBeside(t *testing.T) {
	_, needs := joined()
	s := sit(t, needs)
	s.sees("Ready")
	s.glass.mu.Lock()
	s.glass.cells = newGlass(160, 40).cells
	s.glass.mu.Unlock()
	s.device.Resize(160, 40)
	s.tap("[ Actions ]", "  Help and updates")
	s.tap("[ Beside ]")
	s.sees("[ Below ]")
	s.show("BESIDE")
	s.sees("A new conversation")
	s.tap("Write to the Marshal")
	s.press("still here")
	s.sees("[ + ] still here")
	s.sees("[ Close ]")
	s.tap("[ Below ]")
	s.sees("[ On top ]")
	s.show("BELOW")
	s.press("\x1b") // the keys are the page's or the box's: Escape closes it in both
	s.loses("[ On top ]")
	s.press("!")
	s.sees("still here!")
}

// frame paints once without a terminal.
func frame(needs Needs, cols, rows int, how func(*window)) string {
	g := newGlass(cols, rows)
	w := newWindow(needs, device.Attach(strings.NewReader(""), g, cols, rows), true)
	defer w.device.Close()
	w.cols, w.rows, w.ctx = cols, rows, context.Background()
	how(w)
	w.paint()
	return g.text()
}

func TestNarrowStillAndPlain(t *testing.T) {
	_, needs := joined()
	engines, _, _ := needs.Engines(context.Background())
	text := frame(needs, 50, 20, func(w *window) {
		w.engines, w.web = engines, "x"
		w.project.Name = strings.Repeat("a-long-project-name", 4)
	})
	if !strings.Contains(text, "Engine One Large Thorough") || !strings.Contains(text, "Ready") || strings.Contains(text, "Open in browser") {
		t.Fatalf("the model gave way:\n%s", text)
	}
	text = frame(needs, 80, 24, func(w *window) {
		w.able = device.Ability{Plain: true, Few: true, Still: true}
		w.style = Look{Appearance: "dark"}
		w.main.turn = &turn{began: true, since: w.now().Add(-3 * time.Second)}
		w.add(w.main, screen.Entry{Kind: screen.Step, Text: "Read “é”", State: screen.Done})
	})
	if !strings.Contains(text, "* Working  3 s") || !strings.Contains(text, "+ Read “é”") || strings.ContainsAny(text, "─●✓·") {
		t.Fatalf("not plain or not still:\n%s", text)
	}
}

// Quiet things: a newer Marshal, items of the status line, changes in the folder.
func TestSmallThings(t *testing.T) {
	_, needs := joined()
	looks := make(chan Look, 1)
	looks <- Look{StatusLine: []string{"branch", "turn"}}
	needs.Settings.Look = func(context.Context) <-chan Look { return looks }
	needs.StatusItem = func(_ context.Context, item string) string { return item + " main +2" }
	needs.Install.NewVersion = func(context.Context) Update { return Update{Newer: true, Version: "9.9"} }
	needs.Install.LookForUpdate = func(context.Context) Update { return Update{Newer: true, Version: "9.9", Sentence: "9.9 is out."} }
	needs.Work = Work{Functions: func(context.Context) []Function { return nil },
		Sources: func(context.Context) ([]Source, error) {
			return []Source{{ID: "folder", Name: "Not committed yet"}}, nil
		},
		Changes: func(_ context.Context, id string) (Diff, error) {
			return Diff{Files: []Changed{{Path: id + ".txt", Change: "added"}}}, nil
		}}
	s := sit(t, needs)
	s.sees("branch main +2 · Ready")
	s.tap("[ Marshal 9.9 is out ]")
	s.sees("9.9 is out.")
	s.tap("[ Close ]", "[ Actions ]", "  Functions")
	s.tap("  What has changed", "  Not committed yet")
	s.sees("folder.txt")
}

// No size breaks what waits, folds, stands beside or is drawn with few signs, and
// nothing is wider than the screen (glass panics on that).
func TestSizesOfTheRest(t *testing.T) {
	_, needs := joined()
	needs.Queue.List = func(context.Context, string) ([]Queued, error) { return nil, nil }
	long := strings.Repeat("宽 words ", 30)
	for _, cols := range []int{1, 2, 5, 9, 14, 23, 38, 51, 77, 100, 119, 120, 121, 140, 200} {
		for _, rows := range []int{1, 3, 6, 9, 14, 22, 29, 30, 31, 44, 70} {
			for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
				for _, place := range []screen.Place{screen.Over, screen.Beside, screen.Below} {
					frame(needs, cols, rows, func(w *window) {
						w.able, w.place, w.web, w.newer = able, place, "x", long
						w.queued = []Queued{{ID: "a", Text: long, Files: []File{{Name: long}}}, {ID: "b", Text: "b", Held: true}}
						w.pasted = []string{long, strings.Repeat("a\n", 90)}
						w.results = []Run{{ID: "r", Task: Task{Title: long}}}
						w.style, w.styled = Look{StatusLine: []string{"branch", "engine", "tokens", "turn", "speed"}}, true
						w.items = map[string]string{"branch": long}
						w.tokens = Facts{TokensIn: 9999999, TokensOut: 88888, Took: time.Second}
						w.add(w.main, screen.Entry{Kind: screen.Step, Text: long, Output: strings.Repeat(long+"\n", 9), State: screen.Done})
						w.paint()
						w.main.turn = &turn{began: true, thinking: true, thought: long, cancel: func() {}}
						w.paint()
						w.openSheet(&sheet{title: long, look: func(string) {}, rows: func(int) []row {
							both := item(long, long, func() {})
							both.Side = screen.Button{ID: "s", Label: long}
							short := item("a", "", func() {})
							short.Side = screen.Button{ID: "s", Label: "Change"}
							return []row{both, short}
						}})
						w.paint()
						w.boxed = true
					})
				}
			}
		}
	}
}
