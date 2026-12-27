package terminal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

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

// Changes of the user that are in the way of a merge are committed or put aside with one
// click, and the page says where they are.
func TestOwnChangesInTheWay(t *testing.T) {
	t.Run("ordered in a conversation", func(t *testing.T) { checkMerge(t, "here", "another", "here") })
	t.Run("ordered on the page", func(t *testing.T) { checkMerge(t, "", "another", "another") })
	t.Run("no conversation", func(t *testing.T) { checkMerge(t, "", "", "") })
}

func checkMerge(t *testing.T, origin, open, want string) {
	_, needs := joined()
	var mu sync.Mutex
	run := Run{Conversation: origin, Decision: "shown", ID: "r1", Task: Task{Title: "Water"}, State: RunFinished, Branch: "worker-1"}
	did := make(chan string, 2)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Runs:      func() ([]Run, error) { mu.Lock(); defer mu.Unlock(); return []Run{run}, nil },
		Accept: func(_ context.Context, id, decision, conversation string) (Delivery, error) {
			if decision != "shown" || id != "r1" || conversation != want {
				t.Error("wrong merge destination")
			}
			mu.Lock()
			defer mu.Unlock()
			run.Decision = "blocked"
			run.InTheWay = []string{"beds.txt"}
			return Delivery{}, errors.New("Nothing was merged.")
		},
		AcceptPast: func(_ context.Context, id, decision, conversation string, files []string, aside bool) (Delivery, string, error) {
			mu.Lock()
			defer mu.Unlock()
			if decision != run.Decision || conversation != want {
				t.Error("wrong retry conversation")
			}
			if len(files) == 1 { // another one is in the way since
				run.Decision = "changed"
				run.InTheWay = []string{"beds.txt", "paths.txt"}
				return Delivery{}, "", errors.New("Another file is in the way.")
			}
			run.State, run.InTheWay = RunAccepted, nil
			did <- fmt.Sprint(id, " ", files, " ", aside)
			return Delivery{Into: "main"}, "Your changes to beds.txt are put aside.", nil
		},
	}
	s := sit(t, needs)
	s.post(func(w *window) { w.main.conversation = open; w.openRun("r1", w.closePage) })
	s.tap("[ Merge it into your branch ]")
	s.sees("Nothing was merged.")
	s.sees("beds.txt")
	s.sees("[ Commit my changes, then merge ]")
	s.show("IN THE WAY")
	s.tap("[ Put my changes aside, then merge ]")
	s.sees("Another file is in the way.")
	s.sees("paths.txt")
	s.tap("[ Put my changes aside, then merge ]")
	s.did(did, "r1 [beds.txt paths.txt] true")
	s.sees("Your changes to beds.txt are put aside.")
	s.loses("then merge ]")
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

// The open page of what has changed sees files that the user changes himself.
func TestSourcesAreReadAgain(t *testing.T) {
	_, needs := joined()
	var mu sync.Mutex
	var changed []Source
	needs.Work.Functions = func(context.Context) []Function { return nil }
	needs.Work.Sources = func(context.Context) ([]Source, error) { mu.Lock(); defer mu.Unlock(); return changed, nil }
	s := sit(t, needs)
	s.within(func(w *window) bool { w.openSources(); return true })
	s.sees("Nothing has changed here.")
	mu.Lock()
	changed = []Source{{ID: "w", Name: "Changes in no commit yet"}}
	mu.Unlock()
	s.within(func(w *window) bool { w.readAgain(); return true })
	s.sees("Changes in no commit yet")
}

// While a review runs the page says so and offers no second one.
func TestUnderReview(t *testing.T) {
	c := newCrew()
	c.jobs, c.runs = nil, []Run{{ID: "r1", Task: Task{Title: "Rake"}, State: RunFinished, Branch: "b1", Reviewing: true}}
	_, needs := c.needs()
	needs.Work.Review = func(context.Context, string, Choice) <-chan Event { return nil }
	s := c.sit(t, needs)
	s.tap("[ A result waits for you ]")
	s.sees("being reviewed")
	if strings.Contains(s.glass.text(), "fresh eyes") {
		t.Error("a second review is offered")
	}
	c.change(func() { c.runs[0].Reviewing = false })
	s.sees("[ Let fresh eyes look at it ]")
}

// The reviews of the user's own changes are found again, also when nothing has changed since,
// and the one that has just ended is opened by its button.
func TestReviewsOfOwnChanges(t *testing.T) {
	c := newCrew()
	c.jobs, c.runs = nil, nil
	_, needs := c.needs()
	needs.Work.Sources = func(context.Context) ([]Source, error) {
		return []Source{{ID: "folder", Name: "Not committed yet"}}, nil
	}
	needs.Work.Changes = func(context.Context, string) (Diff, error) { return Diff{Files: []Changed{{Path: "a.txt"}}}, nil }
	needs.Work.ReviewChanges = func(context.Context, string, Choice) <-chan Event { return c.stream }
	needs.Work.OwnReviews = func() ([]OwnReview, error) {
		return []OwnReview{{ID: "gone", Name: "An old commit"},
			{ID: "folder", Name: "Not committed yet", Review: Review{Engine: "one", Findings: []Finding{{Place: "a.txt:3", Wrong: "The gate is open."}}}}}, nil
	}
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Functions", "  What has changed")
	s.sees("1 finding")
	s.show("REVIEWS")
	s.tap("  An old commit")
	s.sees("Nothing is wrong.")
	s.post(func(w *window) { w.openSource(Source{ID: "folder", Name: "Not committed yet"}) })
	s.tap("[ Let fresh eyes look at it ]")
	c.stream <- Event{Kind: Finished, Job: "j1"}
	close(c.stream)
	s.tap("[ Show the review ]")
	s.sees("The gate is open.")
}

// The user goes on in an ended worker's own session, which stays open until a click.
func TestReopen(t *testing.T) {
	c := newCrew()
	c.jobs, c.runs = nil, []Run{{ID: "r1", Task: Task{Title: "Rake"}, State: RunFinished, Branch: "b1", Reopens: true}}
	_, needs := c.needs()
	needs.Work.Reopen = func(_ context.Context, run, words string) <-chan Event { c.did <- run + " " + words; return c.stream }
	needs.Work.LetFinish = func(run string) error { c.did <- "finish " + run; return nil }
	s := sit(t, needs)
	s.tap("[ A result waits for you ]", "[ Go on in its own session ]")
	s.press("Why the left side?")
	s.sees("Why the left side?")
	s.tap("[ Go on with it ]")
	s.did(c.did, "r1 Why the left side?")
	c.stream <- Event{Kind: TextPiece, Job: "r9", Text: "It was dry."}
	s.sees("It was dry.")
	s.tap("[ Let it finish ]")
	s.did(c.did, "finish r9")
	s.gone("[ Let it finish ]")
	c.stream <- Event{Kind: Finished, Job: "r9"}
	close(c.stream)
}

// Of one task only the newest version stands in the lists, and a merge that was mended
// says that the user's own lines may be gone.
func TestVersionsOfATask(t *testing.T) {
	_, needs := joined()
	at := time.Date(2026, 1, 5, 13, 0, 0, 0, time.Local)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "deliver", Name: "Deliver", Ready: true}} },
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r3", Task: Task{Title: "Water"}, State: RunFinished, Branch: "b3", Started: at.Add(-time.Minute), Ended: at, Dropped: []Dropped{{Path: "greet.go", Lines: []string{"\treturn \"HELLO\""}}}},
				{ID: "r2", Task: Task{Title: "Water"}, State: RunAccepted, Branch: "b2", Started: at.Add(-time.Hour - time.Minute), Ended: at.Add(-time.Hour), GoneOn: true, Next: "r3"},
				{ID: "r1", Task: Task{Title: "Water"}, State: RunFinished, Branch: "b1", Started: at.Add(-2*time.Hour - time.Minute), Ended: at.Add(-2 * time.Hour), GoneOn: true, Next: "r3"}}, nil
		},
		Accept: func(context.Context, string, string, string) (Delivery, error) { return Delivery{}, nil },
	}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Deliver")
	s.sees("finished  13:00")
	if text := s.glass.text(); strings.Contains(text, "11:00") || strings.Contains(text, "earlier") {
		t.Fatalf("an earlier version is offered:\n%s", text)
	}
	s.tap("  Water")
	s.sees(`− return "HELLO"`)
	s.sees("[ Merge it into your branch ]")
	s.show("MENDED")
	s.tap("[ Close ]")
	s.menu("Functions")
	s.tap("  All workers", "[ Show 2 earlier versions ]")
	s.sees("earlier version  12:00")
	s.sees("earlier version  11:00")
	if strings.Contains(s.glass.text(), "merged") {
		t.Fatal("an earlier version is called merged")
	}
	s.show("VERSIONS")
	s.tap("earlier version  11:00")
	s.sees("Another worker went on from this work.")
	s.tap("[ Show the newest version ]")
	s.sees("this goes that stands in your branch now")
}

// Findings are read as findings where a reviewer writes them.
func TestFindingsInTheReview(t *testing.T) {
	_, needs := joined()
	text := frame(needs, 100, 30, func(w *window) {
		w.add(w.main, screen.Entry{Kind: screen.Reply, Text: "Finding: medium | a.txt:1 | It is left over.\nFinding: low | b.md:4 | It promises too"})
	})
	if strings.Contains(text, "Finding:") || strings.Contains(text, "|") || !strings.Contains(text, "Medium  a.txt:1\n") || !strings.Contains(text, "It is left over.") {
		t.Fatal(text)
	}
}

// What an earlier Marshal has left is shown, and no click here removes it.
func TestOlderLeftoversStay(t *testing.T) {
	_, needs := joined()
	needs.Work.Functions = func(context.Context) []Function { return nil }
	needs.Work.Leftovers = func(context.Context) ([]Leftover, error) {
		return []Leftover{{ID: "o", Title: "Hours", Folder: true, Size: 2048, Branch: "old/hours", Older: true}}, nil
	}
	needs.Work.RemoveLeftovers = func(context.Context, []string, bool, bool) (Removed, error) {
		t.Error("removed")
		return Removed{}, nil
	}
	s := sit(t, needs)
	s.tap("[ Functions ]", "  What old work has left")
	s.sees("belongs to the earlier Marshal, so it stays as it is")
	s.tap("  Hours")
	s.sees("old/hours")
	s.show("LEFT BY AN EARLIER ONE")
	if strings.Contains(s.glass.text(), "Remove") {
		t.Error("it can be removed")
	}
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

// A refresh can finish between the last paint and the mouse press.
func TestMergeBeforeRepaint(t *testing.T) {
	_, n := joined()
	var version kept[string]
	version.set("first")
	n.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "run", Decision: version.get(), State: RunFinished, Branch: "work", Task: Task{Title: "Orders"}}}, nil
	}
	clicked := make(chan string, 1)
	n.Work.Accept = func(_ context.Context, run, decision, conversation string) (Delivery, error) {
		clicked <- decision
		return Delivery{}, errors.New("This work changed.")
	}
	s := sit(t, n)
	s.post(func(w *window) { w.openRun("run", w.closePage) })
	const merge = "[ Merge it into your branch ]"
	s.sees(merge)
	if !s.within(func(w *window) bool {
		x, y, ok := s.glass.find(merge)
		if !ok {
			return false
		}
		version.set("second")
		w.readAgain()
		for w.page.rereading {
			select {
			case apply := <-w.posts:
				apply()
			case <-time.After(time.Second):
				return false
			}
		}
		s.pass(time.Second)
		x += 10
		s.take(w, fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x, y, x, y))
		return true
	}) {
		t.Fatal("could not refresh between frames")
	}
	s.did(clicked, "first")
	s.sees("This work changed.")
}

func TestResultEndTimes(t *testing.T) {
	_, needs := joined()
	start := time.Date(2026, 1, 5, 6, 8, 40, 0, time.Local)
	needs.Work.Runs = func() ([]Run, error) {
		return []Run{
			{ID: "orders", Task: Task{Title: "Build orders"}, Branch: "orders", State: RunFinished, Started: start, Ended: start.Add(85 * time.Second)},
			{ID: "basket", Task: Task{Title: "Build basket"}, Branch: "basket", State: RunFinished, Started: start, Ended: start.Add(56 * time.Second)},
		}, nil
	}
	s := sit(t, needs)
	s.tap("[ 2 results wait for you ]")
	s.sees("finished  06:10")
	s.sees("finished  06:09")
	s.tap("Build orders")
	s.sees("finished · 06:10")
	s.sees("1 min 25 s")
}

func TestResultWithOnlyStartTime(t *testing.T) {
	_, needs := joined()
	needs.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "shop", Task: Task{Title: "Build shop"}, Branch: "shop", State: RunFinished,
			Started: time.Date(2026, 1, 5, 6, 8, 0, 0, time.Local)}}, nil
	}
	s := sit(t, needs)
	s.tap("[ A result waits for you ]")
	s.sees("06:08 (start)")
}
