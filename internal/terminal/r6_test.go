package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
)

// Why an engine asks stands on the card as its own words, and a reply that failed for
// want of a sign-in has the button for it.
func TestReasonAndSignIn(t *testing.T) {
	w, needs := joined()
	did := make(chan string, 4)
	needs.SignInAt = func(_ context.Context, at SignInPlace) <-chan StepLine {
		did <- at.Engine + "/" + at.Account
		out := make(chan StepLine, 1)
		out <- StepLine{Line: "You are signed in.", Done: true}
		close(out)
		return out
	}
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: Question, Conversation: "c9", QuestionID: "q", Text: "May I dig?", Reason: "The bed is dry.", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}}
	s.sees("The engine says why: “The bed is dry.”")
	s.tap("[ Yes ]")
	s.show("REASON")
	w.stream <- Event{Kind: Failed, Text: "Nobody is signed in.", SignIn: &SignInPlace{Engine: "two", Account: "a2"}}
	close(w.stream)
	s.tap("[ Sign in to Engine Two ]")
	s.did(did, "two/a2")
	s.sees("You are signed in.")
	s.tap("[ Write your message again ]")
	s.sees("[ + ] dig")
}

// A mode that the engine went into between two replies goes with the next message. News
// that this window does not know changes nothing.
func TestPermissionMovedBetweenReplies(t *testing.T) {
	w, needs := permitted()
	news := make(chan News)
	needs.News = func(context.Context) <-chan News { return news }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) { return nil, nil }
	s := sit(t, needs)
	s.say(w, "hello")
	s.ends(w, Event{Kind: Thinking, Conversation: "c9", On: true}, Event{Kind: Finished})
	engines, _, _ := needs.Engines(context.Background())
	to := engines[0].Permissions[len(engines[0].Permissions)-1]
	news <- News{Conversation: "elsewhere", Kind: PermissionMoved, Permission: engines[0].Permissions[0].ID}
	news <- News{Conversation: "c9", Kind: PermissionMoved + 40}
	news <- News{Conversation: "c9", Kind: PermissionMoved, Permission: to.ID}
	s.lastHas(to.Name)
	s.sees("Ready")
	if strings.Contains(s.glass.text(), "At work in another conversation") {
		t.Fatal("news of a mode was taken for a reply")
	}
	w.stream = make(chan Event)
	if m := s.say(w, "again"); m.Permission != to.ID {
		t.Fatalf("sent with %q", m.Permission)
	}
	close(w.stream)
}

// A worker that met a limit can wait for its end or go on with another engine.
func TestWorkerAtALimit(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	until := time.Date(2026, 1, 5, 16, 30, 0, 0, time.Local)
	stream := make(chan Event)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Build:     func(context.Context, Task, Choice) <-chan Event { return stream },
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r1", Task: Task{Title: "Water"}, Engine: "one", State: RunFailed, Branch: "b1", Why: "The limit is reached.",
				Limit: &UsedUp{Until: until, Engine: "one"}}}, nil
		},
		GoOn: func(_ context.Context, run string, c Choice) <-chan Event {
			did <- run + " with " + c.EngineID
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
	if strings.Contains(s.glass.text(), "Go on with Engine One") {
		t.Fatal("the engine without room is offered")
	}
	s.tap("[ Go on with Engine Two ]")
	s.did(did, "r1 with two")
	s.menu("Functions")
	s.tap("  All workers", "  Water", "[ Wait until 16:30, then go on with Engine One ]")
	s.did(did, "r1 at 16:30:05")
}

// Work that was ordered elsewhere is found without taking the screen, and its question is
// answered here. One that has its answer already, or gets it elsewhere, calls nobody.
func TestWorkOrderedInTheChat(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	var mu sync.Mutex
	asks, watched := "q2", 0
	set := func(id string) { mu.Lock(); defer mu.Unlock(); asks = id }
	stream := make(chan Event)
	yes := []QuestionChoice{{ID: "y", Label: "Yes"}}
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Jobs: func() []WorkJob {
			mu.Lock()
			defer mu.Unlock()
			return []WorkJob{{ID: "r7", What: "build", Run: "r7", Title: "Dig a pond", Asks: asks}}
		},
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r7", Engine: "two", Model: "swift", State: RunRunning}}, nil
		},
		Watch: func(_ context.Context, id string) (<-chan Event, bool) {
			mu.Lock()
			defer mu.Unlock()
			watched++
			return stream, id == "r7"
		},
		AnswerJob: func(job, question, choice string) error { did <- job + question + choice; set(""); return nil },
		StopJob:   func(string) {},
	}
	s := sit(t, needs)
	s.sees("[ 1 at work ]")
	s.sees("A new conversation") // the screen stays
	stream <- Event{Kind: Question, Job: "r7", QuestionID: "q1", Text: "Here?", Choices: yes}
	stream <- Event{Kind: Question, Job: "r7", QuestionID: "q2", Text: "How deep?", Choices: yes}
	s.tap("[ A worker asks ]")
	s.sees("How deep?")
	s.lastHas("Engine Two Swift")
	s.sees("Answered") // the first one
	s.show("A JOB OF THE CHAT")
	s.tap("[ Yes ]")
	s.did(did, "r7q2y")
	s.sees("✓ Yes")
	s.tap("[ Back to the conversation ]")
	set("q3")
	stream <- Event{Kind: Question, Job: "r7", QuestionID: "q3", Text: "How wide?", Choices: yes}
	s.sees("[ A worker asks ]")
	set("") // the other window was first
	s.sees("[ 1 at work ]")
	stream <- Event{Kind: Finished, Job: "r7"}
	close(stream)
	s.sees("Build: Dig a pond has finished.")
	mu.Lock()
	defer mu.Unlock()
	if watched != 1 {
		t.Fatalf("followed %d times", watched)
	}
}

func TestHelpers(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: Helpers, Steps: []ToDoStep{{"Look for stones", ActivityStarted}, {"Fetch the spade", ActivityDone}}}
	s.sees("Helpers: 1 of 2 done")
	s.sees("• Look for stones")
	w.stream <- Event{Kind: Helpers}
	s.loses("Helpers")
	w.stream <- Event{Kind: Finished}
	close(w.stream)
}

func TestGitName(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	needs.Install = Install{
		FirstUse: func(context.Context) []Check {
			return []Check{{Name: "Your name in Git", Sentence: "Git does not know it.", CanWait: true, Button: &CheckButton{Label: "Tell Git your name", Step: StepGitName}}}
		},
		SaveGitName: func(_ context.Context, name, email string) error { did <- name + "|" + email; return nil },
	}
	s := sit(t, needs)
	s.menu("Help and updates")
	s.tap("  Is everything ready here", "[ Tell Git your name ]")
	s.press("Ada Gardener")
	s.tap("[ Save it ]")
	s.sees("your email in the line under it")
	s.press("\rada@example.org")
	s.tap("[ Save it ]")
	s.did(did, "Ada Gardener|ada@example.org")
	s.sees("Git knows your name now.")
}

// What a memory says now is changed or forgotten only as the user has seen it.
func TestMemoryAsSeen(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 8)
	seen := time.Date(2026, 1, 4, 9, 0, 0, 0, time.Local)
	hidden := make(chan []NotTold, 1)
	hidden <- nil
	home := t.TempDir()
	t.Setenv("HOME", home)
	stale := true
	needs.Memory = Memory{
		Waiting: func() ([]Candidate, error) {
			return []Candidate{{ID: "w", Title: "Use the hose", Changed: seen, Choices: []QuestionChoice{{ID: "keep", Label: "Keep"}}}}, nil
		},
		ChooseSeen: func(id, choice string, at time.Time) error {
			did <- id + choice + at.Format("15:04")
			if stale {
				stale = false
				return errors.New("this memory was changed in the meantime; look at it again first")
			}
			return nil
		},
		Search: func(string) ([]Remembered, error) {
			return []Remembered{{ID: "m1", Title: "Water at dusk", Body: "Never at noon.", Kind: "decision", Made: seen, Changed: seen}}, nil
		},
		EditSeen: func(id, title, body, kind string, at time.Time) error {
			did <- id + title + "|" + body + at.Format("15:04")
			return nil
		},
		Forget: func(id, why string, at time.Time) error { did <- id + why + at.Format("15:04"); return nil },
		History: func(string) ([]MemoryStep, error) {
			return []MemoryStep{{What: "kept", At: seen}, {What: "changed", At: seen.Add(time.Hour), By: "you", Before: &MemoryText{"Water at dawn", "Early.", "fact"}}}, nil
		},
		BringBack: func(id string, at time.Time) error { did <- "back " + id + at.Format("15:04"); return nil },
		Gone: func() ([]MemoryGone, error) {
			return []MemoryGone{{Title: "Old hose", Kind: "fact", Kept: true, Why: "It leaked", At: seen}}, nil
		},
		WriteFile: func() (string, []byte, error) { return "memories.json", []byte("all of it"), nil },
		LookInFile: func(content []byte) ([]MemoryInFile, error) {
			if string(content) != "all of it" {
				return nil, errors.New("another file")
			}
			return []MemoryInFile{{ID: "f1", Title: "Sow in May"}, {ID: "f2", Title: "Rake"}, {ID: "f3", Title: "Water", Known: true}}, nil
		},
		TakeFromFile: func(_ []byte, ids []string) (int, error) {
			did <- "take " + strings.Join(ids, ",")
			return len(ids), nil
		},
		NotTold: func() ([]NotTold, error) { h := <-hidden; hidden <- h; return h, nil },
		Tell: func(reader, author string, told bool) error {
			did <- fmt.Sprint(reader, "<", author, told)
			<-hidden
			hidden <- []NotTold{{reader, author}}
			return nil
		},
	}
	s := sit(t, needs)
	s.tap("[ Keep ]")
	s.did(did, "wkeep09:00")
	s.sees("This memory was changed in the meantime; look at it again first.")
	s.tap("[ Keep ]") // it waits again
	s.did(did, "wkeep09:00")
	s.menu("Memory")
	s.tap("  Water at dusk", "[ What happened to it ]")
	s.sees("Water at dawn")
	s.show("HISTORY")
	s.tap("[ Bring this text back ]")
	s.did(did, "back m110:00")
	s.tap("  Water at dusk", "[ Change it ]")
	s.press("!")
	s.tap("[ Remember it ]")
	s.did(did, "m1Water at dusk|Never at noon.!09:00")
	s.tap("  Water at dusk", "[ Forget it ]")
	s.press("Too wet")
	s.tap("[ Yes, forget it ]")
	s.did(did, "m1Too wet09:00")

	s.tap("[ Forgotten ones, files and engines ]", "  What was forgotten")
	s.sees("“It leaked”")
	s.tap("[ Back ]", "  Save all memories in a file")
	s.tap("[ Save the memories in this folder ]")
	s.sees("It is saved in")
	if got, err := os.ReadFile(filepath.Join(home, "memories.json")); err != nil || string(got) != "all of it" {
		t.Fatalf("%q %v", got, err)
	}
	s.tap("[ Back ]", "  Take memories from a file", "  memories.json")
	s.sees("is here already")
	s.show("A FILE WITH MEMORIES")
	s.tap("● Rake", "[ Keep 1 memory ]") // the file is outside the message
	s.did(did, "take f1")
	s.sees("1 memory is new here.")
	s.tap("[ Forgotten ones, files and engines ]", "  Which engine is told of whose work")
	s.sees("What Engine Two did is told to")
	s.tap("● Engine Two")
	s.did(did, "two<onefalse")
	s.show("WHO IS TOLD")
}

func TestTestsGoalLeftoversAndBranches(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 8)
	streams := make(chan chan Event, 4)
	begin := func(what string) <-chan Event {
		did <- what
		one := make(chan Event)
		streams <- one
		return one
	}
	var mu sync.Mutex
	goal := Goal{Orders: []string{"Make a garden"}, Requirements: "No plastic"}
	needs.Work = Work{
		Functions:    func(context.Context) []Function { return nil },
		Check:        func(_ context.Context, run string) <-chan Event { return begin("check " + run) },
		CheckCommand: func() string { return "go test ./..." },
		LastCheck: func() (*TestRun, error) {
			return &TestRun{Command: "go test ./...", State: "failed", Output: "a.go:3 leaks"}, nil
		},
		Goal: func() (Goal, error) { mu.Lock(); defer mu.Unlock(); return goal, nil },
		SaveNotes: func(requirements, design string) error {
			mu.Lock()
			defer mu.Unlock()
			goal.Requirements, goal.Design = requirements, design
			did <- requirements + "|" + design
			return nil
		},
		ForgetGoal: func() error { did <- "forget"; return nil },
		Design: func(_ context.Context, text string, _ []File, c Choice) <-chan Event {
			return begin(text + " " + c.EngineID)
		},
		ReviewPlan: func(_ context.Context, c Choice) <-chan Event { return begin("plan " + c.EngineID) },
		Leftovers: func(context.Context) ([]Leftover, error) {
			return []Leftover{{ID: "l1", Title: "Weed", State: RunAccepted, Folder: true, Size: 5e6, Branch: "b1", Merged: true},
				{ID: "l2", Title: "Dig", State: RunDeclined, Branch: "b2", Commits: true}}, nil
		},
		RemoveLeftovers: func(_ context.Context, ids []string, branches, lose bool) (Removed, error) {
			did <- fmt.Sprint(ids, branches, lose)
			return Removed{Folders: 1, Freed: 5e6, Kept: []string{"The folder of Dig has files of its own."}}, nil
		},
		Branches: func(context.Context) ([]Branch, error) {
			return []Branch{{Name: "spring", Title: "Sow", Ahead: 2}}, nil
		},
		Bring: func(_ context.Context, name string) error { did <- "bring " + name; return nil },
	}
	s := sit(t, needs)
	s.menu("Functions")
	s.sees("What old work has left")
	s.show("FUNCTIONS")
	s.tap("  The tests of the project")
	s.sees("They failed.")
	s.sees("a.go:3 leaks")
	s.tap("[ Run the tests now ]")
	s.did(did, "check ")
	one := <-streams
	one <- Event{Kind: TextPiece, Job: "t1", Text: "a.go:3 leaks"}
	one <- Event{Kind: Finished, Job: "t1"}
	close(one)
	s.tap("[ Show how they ended ]")
	s.sees("They failed.")
	s.tap("[ Close ]")

	s.menu("Functions")
	s.tap("  What the tasks are for")
	s.sees("No plastic")
	s.show("GOAL")
	s.tap("[ Write what always holds ]")
	s.sees("▌ No plastic")
	mu.Lock()
	goal.Design = "Three beds" // an engine writes it in the meantime
	mu.Unlock()
	s.press(" at all")
	s.tap("[ Save it ]")
	s.did(did, "No plastic at all|Three beds")
	s.tap("[ Let an engine write the design ]", "[ Write the design ]")
	s.did(did, "Make a garden one")
	two := <-streams
	two <- Event{Kind: Finished, Job: "d1"}
	close(two)
	s.tap("[ Show the design ]", "[ Let fresh eyes look at the plan ]")
	s.did(did, "plan one")
	three := <-streams
	three <- Event{Kind: Finished, Job: "p1"}
	close(three)
	s.tap("[ Show the review ]")
	s.sees("What the tasks are for")
	s.tap("[ Close ]")

	s.menu("Functions")
	s.tap("  What old work has left")
	s.sees("its work is only in its branch")
	s.show("LEFTOVERS")
	s.tap("[ Remove 1 folder, 5.0 MB ]")
	s.did(did, "[l1] false false")
	s.sees("The folder of Dig has files of its own.")
	s.tap("  Dig")
	s.sees("  b2")
	s.tap("[ Remove the branch, too ]")
	s.sees("it is lost for good")
	s.tap("[ Yes, remove the branch and lose the work ]")
	s.did(did, "[l2] true true")
	s.tap("[ Close ]")
	s.menu("Functions")
	s.tap("  Take in a branch", "  spring")
	s.did(did, "bring spring")
}

type shut struct {
	io.Reader
	closed chan string
}

func (s shut) Close() error { s.closed <- "closed"; return nil }

func TestCopiesAndTalks(t *testing.T) {
	w, needs := joined()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, "garden.marshal-copy"), []byte("older"), 0o600); err != nil {
		t.Fatal(err)
	}
	did := make(chan string, 8)
	needs.Copies = Copies{
		List: func() ([]SavedCopy, int, error) {
			return []SavedCopy{{ID: "k1", Name: "garden", Same: true, Size: 2e6}}, 1, nil
		},
		Save:   func() error { did <- "save"; return nil },
		Check:  func(id string) error { did <- "check " + id; return errors.New("this copy is damaged") },
		Remove: func(id string) error { did <- "remove " + id; return nil },
		Open: func(id string) (string, io.ReadCloser, error) {
			return "garden.marshal-copy", shut{strings.NewReader("whole"), did}, nil
		},
		Take: func(from io.Reader) error { all, _ := io.ReadAll(from); did <- "take " + string(all); return nil },
	}
	needs.Elsewhere = func(context.Context) ([]Talk, []string, error) {
		return []Talk{{ID: "far", Title: "Which seeds", Engine: "Engine Two"}, {Title: "Too old"}}, []string{"One folder could not be read."}, nil
	}
	s := sit(t, needs)
	s.menu("Help and updates")
	s.tap("  Saved copies of what Marshal keeps")
	s.sees("1 copy cannot be read.")
	s.tap("[ Save a copy now ]")
	s.did(did, "save")
	s.sees("The copy is saved.")
	s.show("COPIES")
	s.tap("  garden", "[ Is it whole? ]")
	s.did(did, "check k1")
	s.sees("This copy is damaged.")
	s.tap("[ Save it as a file, for another disk or computer ]", "[ Save the copy in this folder ]")
	s.did(did, "closed")
	s.sees("2.marshal-copy") // the other file stays
	if got, _ := os.ReadFile(filepath.Join(home, "garden.marshal-copy")); string(got) != "older" {
		t.Fatalf("overwritten with %q", got)
	}
	s.tap("[ Back ]", "[ Remove it ]", "[ Yes, remove it ]")
	s.did(did, "remove k1")
	s.tap("[ Add a copy from a file ]", "  garden 2.marshal-copy")
	s.did(did, "take whole")
	s.sees("The copy is in the list.")
	s.tap("[ Close ]")
	s.menu("Conversations")
	s.tap("[ Conversations held outside Marshal ]")
	s.sees("One folder could not be read.")
	s.sees("It cannot be shown here.")
	s.show("ELSEWHERE")
	s.tap("  Which seeds")
	s.did(w.opened, "far")
	s.sees("The one in the title.")
}

// No size breaks the new rows, also with few signs.
func TestSizesOfRound6(t *testing.T) {
	_, needs := joined()
	needs.SignInAt = func(context.Context, SignInPlace) <-chan StepLine { return nil }
	needs.Elsewhere = func(context.Context) ([]Talk, []string, error) { return nil, nil, nil }
	long := strings.Repeat("宽 words ", 30)
	engines, _, _ := needs.Engines(context.Background())
	for _, cols := range []int{1, 9, 23, 30, 51, 77, 100, 121} {
		for _, rows := range []int{1, 9, 14, 30, 70} {
			for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
				frame(needs, cols, rows, func(w *window) {
					w.able, w.engines = able, engines
					w.main.turn = &turn{began: true, cancel: func() {}, helpers: slices.Repeat([]ToDoStep{{long, ActivityStarted}, {long, 0}}, 5)}
					w.question(w.main, w.main.turn, Event{QuestionID: "q", Text: long, Reason: long, Choices: []QuestionChoice{{ID: "y", Label: long}}})
					w.fail(w.main, long, &Button{Title: long}, &SignInPlace{Engine: "one"})
					w.paint()
					w.openSheet(&sheet{title: long, rows: func(width int) []row {
						return w.limitRows(Run{ID: "r", State: RunFailed, Branch: "b", Limit: &UsedUp{Engine: "one", Model: true}}, width)
					}})
					w.paint()
					w.page = &page{kind: filesPage, show: -1, folder: "/", choosing: true, want: &want{title: long, button: long}}
					w.paint()
					w.page = &page{kind: conversationsPage, show: -1}
					w.paint()
					w.page.kind, w.page.want = sheetPage, nil
					w.page.sheet = &sheet{title: "x", rows: func(width int) []row { return w.reviewRows(&Review{Findings: []Finding{{long, long, "high"}}}, width) }}
				})
			}
		}
	}
}

// What could not be read is not said to be empty.
func TestNotReadIsNotNothing(t *testing.T) {
	_, needs := joined()
	list := make(chan []Leftover, 1)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Check:     func(context.Context, string) <-chan Event { return nil },
		LastCheck: func() (*TestRun, error) { return nil, errors.New("the last run cannot be read") },
		Leftovers: func(context.Context) ([]Leftover, error) {
			select {
			case l := <-list:
				return l, nil
			default:
				return nil, errors.New("the folders cannot be listed")
			}
		},
		RemoveLeftovers: func(context.Context, []string, bool, bool) (Removed, error) { return Removed{Folders: 1}, nil },
	}
	s := sit(t, needs)
	not := func(words string) {
		t.Helper()
		if strings.Contains(s.glass.text(), words) {
			t.Fatal(s.glass.text())
		}
	}
	s.menu("Functions")
	s.tap("  The tests of the project")
	s.sees("The last run cannot be read.")
	s.sees("[ Run the tests now ]")
	not("They were not run yet.")
	s.tap("[ Back ]", "  What old work has left")
	s.sees("The folders cannot be listed.")
	not("Nothing is left")
	list <- []Leftover{{ID: "l1", Title: "Weed", Folder: true}}
	s.tap("[ Back ]", "  What old work has left", "[ Remove 1 folder ]")
	s.sees("The folders cannot be listed.")
	s.sees("1 folder and 0 branches removed")
	not("Nothing is left")
}
