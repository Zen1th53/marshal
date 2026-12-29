//go:build external

package work

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// script is an engine that answers each message by do, which can write into the
// folder. It keeps what it was told.
type script struct {
	mu     sync.Mutex
	told   []string
	opened []Opening
	do     func(folder, text string, stop <-chan struct{}) string
}

func (s *script) texts() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.told, "\n=====\n")
}

func (s *script) text(at int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.told[at]
}

func (b *bench) scripted(do func(folder, text string, stop <-chan struct{}) string) *script {
	s := &script{do: do}
	var mu sync.Mutex
	stops := map[string]chan struct{}{}
	b.needs.Engine = Engine{
		OpenFor: func(_ context.Context, o Opening) (Session, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.opened = append(s.opened, o)
			return o.Folder, nil
		},
		Send: func(_ context.Context, session Session, m Message) <-chan Event {
			folder, stop, out := session.(string), make(chan struct{}, 1), make(chan Event, 4)
			mu.Lock()
			stops[folder] = stop
			mu.Unlock()
			s.mu.Lock()
			s.told = append(s.told, m.Text)
			s.mu.Unlock()
			go func() {
				defer close(out)
				out <- Event{Kind: TextPiece, Text: s.do(folder, m.Text, stop)}
				out <- Event{Kind: Finished, Facts: Facts{Engine: "Script", TokensIn: 10, TokensOut: 2, Duration: time.Second}}
			}()
			return out
		},
		Cancel: func(session Session) error {
			mu.Lock()
			defer mu.Unlock()
			ring(stops[session.(string)])
			return nil
		},
		Close: func(Session) {},
	}
	return s
}

func read(folder, name string) string {
	data, _ := os.ReadFile(filepath.Join(folder, name))
	return string(data)
}

func (b *bench) last(events <-chan Event) (Event, Run) {
	b.t.Helper()
	last := b.read(events)
	if last.Job == "" {
		return last, Run{}
	}
	return last, b.run(last.Job)
}

// until waits for something that another goroutine does.
func until(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not in time: %s", what)
		}
	}
}

// Work that was found wrong goes on from what is there, and one merge takes all.
func TestReworkGoesOn(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	s := b.scripted(func(folder, text string, _ <-chan struct{}) string {
		switch {
		case strings.HasPrefix(text, "You review"):
			return "Finding: high | a.txt:1 | two is missing"
		case strings.Contains(text, "two is missing"):
			put(t, folder, "a.txt", read(folder, "a.txt")+"two\n")
			return "Added two."
		}
		put(t, folder, "a.txt", "one\nmore\n")
		return "Added more."
	})
	_, first := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Count"}, Engine: EngineChoice{Engine: "x", Effort: "low"}}))
	if first.Added != 1 || first.Files != 1 || first.Effort != "low" || first.TokensIn != 10 || first.Took != time.Second || first.Commit == "" {
		t.Errorf("figures %+v", first)
	}
	b.read(b.Review(ctx, ReviewOrder{Run: first.ID}))
	_, second := b.last(b.Rework(ctx, ReworkOrder{Run: first.ID, Findings: true, Note: "Keep it short"}))
	first = b.run(first.ID)
	if second.State != RunFinished || second.From != first.ID || first.Next != second.ID || second.Branch == first.Branch || second.Note != "Keep it short" {
		t.Fatalf("%+v\n%+v", first, second)
	}
	if last := s.told[len(s.told)-1]; !strings.Contains(last, "Added more.") || !strings.Contains(last, "a.txt:1: two is missing (high)") || !strings.Contains(last, "Keep it short") {
		t.Errorf("told %s", last)
	}
	if s.opened[2].Engine.Engine != "x" || s.opened[1].Role != Reviewer || s.opened[2].Role != Worker {
		t.Errorf("%+v", s.opened)
	}
	if d, err := b.Diff(ctx, second.ID); err != nil || d.Added != 2 {
		t.Errorf("not the whole work: %+v %v", d, err)
	}
	if _, err := b.Accept(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if b.run(first.ID).State != RunAccepted || b.git("show", "trunk:a.txt") != "one\nmore\ntwo" {
		t.Errorf("%+v", b.run(first.ID))
	}

	// After the merge it goes on from the user's branch, and only with words.
	if last, _ := b.last(b.Rework(ctx, ReworkOrder{Run: second.ID})); last.Kind != Failed {
		t.Errorf("%+v", last)
	}
	put(t, b.repo, "b.txt", "mine\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "mine")
	_, third := b.last(b.Rework(ctx, ReworkOrder{Run: second.ID, Note: "Also two is missing"}))
	if third.Added != 1 || b.git("show", third.Branch+":b.txt") != "mine" {
		t.Errorf("%+v", third)
	}
}

// A refused merge is solved by a worker; conflict marks never reach the user's branch.
func TestReworkSolvesAConflict(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	solution := ""
	s := b.scripted(func(folder, text string, _ <-chan struct{}) string {
		if strings.Contains(text, "conflict marks") {
			if !strings.Contains(read(folder, "a.txt"), "<<<<<<<") {
				t.Error("no conflict in the folder")
			}
			if solution != "" {
				put(t, folder, "a.txt", solution)
			}
			return "Solved."
		}
		put(t, folder, "a.txt", "worker\n")
		return "Done."
	})
	_, first := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Change a"}}))
	put(t, b.repo, "a.txt", "mine\n")
	b.git("commit", "-q", "-am", "mine")
	if _, err := b.Accept(ctx, first.ID); err == nil || len(b.run(first.ID).Conflict) != 1 {
		t.Fatalf("%v %+v", err, b.run(first.ID))
	}

	last, lazy := b.last(b.Rework(ctx, ReworkOrder{Run: first.ID, Solve: true}))
	if last.Kind != Failed || !strings.Contains(last.Text, "a.txt") {
		t.Errorf("%+v", last)
	}
	if _, err := b.Accept(ctx, lazy.ID); err == nil || b.git("show", "trunk:a.txt") != "mine" {
		t.Errorf("merged with marks: %v", err)
	}
	// The next one knows of the marks, though nothing else is in conflict.
	solution = "both\n"
	last, good := b.last(b.Rework(ctx, ReworkOrder{Run: lazy.ID}))
	if last.Kind != Finished || good.Added != 1 || good.Removed != 1 {
		t.Errorf("%+v %+v\n%s", last, good, s.texts())
	}
	if _, err := b.Accept(ctx, good.ID); err != nil || b.git("show", "trunk:a.txt") != "both" {
		t.Errorf("%v", err)
	}
	if b.run(first.ID).State != RunAccepted {
		t.Error("the first run still waits")
	}

	// A solution that is just the worker's side is a merge all the same.
	solution = "worker\n"
	_, first = b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Change a"}}))
	put(t, b.repo, "a.txt", "mine again\n")
	b.git("commit", "-q", "-am", "mine again")
	_, good = b.last(b.Rework(ctx, ReworkOrder{Run: first.ID, Solve: true}))
	if _, err := b.Accept(ctx, good.ID); err != nil || b.git("show", "trunk:a.txt") != "worker" {
		t.Errorf("%v %+v", err, good)
	}
}

func TestEmptyWorkIsNotMerged(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(string, string, <-chan struct{}) string { return "Nothing to do." })
	_, revision, _ := b.TasksText()
	tasks, _ := b.SaveTasksText("Task: Look\nDo: look", revision)
	_, run := b.last(b.Build(ctx, BuildOrder{Task: tasks[0]}))
	if _, err := b.Accept(ctx, run.ID); !run.Empty || err == nil {
		t.Errorf("%+v %v", run, err)
	}
	if list, _ := b.TaskList(); list[0].State != TaskOpen || list[0].Run != run.ID {
		t.Errorf("%+v", list)
	}
}

// The user's words reach a worker in the same session, at once or after its answer.
func TestSayAndTalk(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	begun := make(chan struct{}, 9)
	s := b.scripted(func(_, text string, stop <-chan struct{}) string {
		begun <- struct{}{}
		if strings.HasPrefix(text, "You do") {
			<-stop
		}
		return "Yes: " + oneLine(text, 20)
	})
	events := b.Build(ctx, BuildOrder{Task: Task{Title: "Long"}})
	id := (<-events).Job
	go b.replay(events)
	<-begun
	if err := b.Talk(id, true); err != nil {
		t.Fatal(err)
	}
	if err := b.Say(id, "How far are you?", true); err != nil {
		t.Fatal(err)
	}
	until(t, "the answer", func() bool {
		all, _ := b.Steps(id)
		return len(all) > 0 && strings.Contains(all[len(all)-1].Activity.Title, "waits for your words")
	})
	if b.run(id).State != Running {
		t.Error("it did not stay")
	}
	b.Say(id, "Go on", false)
	<-begun
	<-begun
	b.Talk(id, false)
	until(t, "the end", func() bool { return b.run(id).State != Running })
	if !strings.Contains(s.told[1], "How far are you?") || !strings.Contains(s.told[1], "bring your task to its end") || !strings.HasPrefix(s.told[2], "Go on\n\nKeep old code in place.\n\nYour branch starts at ") {
		t.Errorf("told %q", s.told[1:])
	}
	run := b.run(id)
	if run.State != RunFinished || run.TokensIn != 30 || len(s.opened) != 1 || !strings.Contains(run.Report, "Yes: The user interrupt") || !strings.Contains(run.Report, "Yes: Go on") {
		t.Errorf("%+v", run)
	}
	if err := b.Say(id, "Late", false); err == nil {
		t.Error("words to a worker that has ended were taken")
	}

	// Another start of Marshal still has the steps.
	other := New()
	other.Connect(b.needs)
	if all, err := other.Steps(id); err != nil || len(all) < 5 {
		t.Errorf("%+v %v", all, err)
	}
}

// Workers wait for a place, for the tasks before them, and are ended after their time.
func TestWaitAndLimits(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	go1 := make(chan struct{})
	b.scripted(func(folder, text string, stop <-chan struct{}) string {
		if strings.Contains(text, "One") {
			put(t, folder, "one.txt", "1\n")
			<-go1
		}
		if strings.Contains(text, "Endless") {
			<-stop
		}
		return "Done."
	})
	var mu sync.Mutex
	rules := Rules{AtOnce: 1}
	b.needs.Rules = func() Rules { mu.Lock(); defer mu.Unlock(); return rules }
	start := func(title string) string {
		events := b.Build(ctx, BuildOrder{Task: Task{Title: title}})
		id := (<-events).Job
		go b.replay(events)
		return id
	}
	one := start("One")
	until(t, "a place", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.taken) == 1 })
	two := start("Two")
	until(t, "the wait", func() bool { return strings.Contains(b.run(two).Waits, "1 worker runs") })
	three := start("Three")
	until(t, "the wait", func() bool { return b.run(three).Waits != "" })
	if n := len(b.Jobs()); n != 3 {
		t.Errorf("%d jobs", n)
	}
	b.Stop(three)
	until(t, "the stop", func() bool { return b.run(three).State == RunStopped })
	if b.run(three).Branch != "" {
		t.Error("a branch was made for work that never started")
	}
	close(go1)
	until(t, "the second", func() bool { return b.run(two).State == RunFinished && b.run(one).State == RunFinished })
}

// A worker that works too long is ended and keeps its work; a silent one is told of.
func TestLongAndSilent(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(folder, _ string, stop <-chan struct{}) string {
		put(t, folder, "half.txt", "half\n")
		<-stop
		return ""
	})
	b.needs.Rules = func() Rules { return Rules{Minutes: 12, Silent: 4} }
	beat, minute = 5*time.Millisecond, 25*time.Millisecond
	defer func() { beat, minute = time.Second, time.Minute }()
	last, run := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Endless"}}))
	if !last.Stopped || run.State != RunStopped || !strings.Contains(run.Why, "after 12 minutes") || run.Added != 1 || run.Empty {
		t.Errorf("%+v %+v", last, run)
	}
	all, _ := b.Steps(run.ID)
	if !strings.Contains(textOf(all), "heard again") { // the last state of the notice
		t.Errorf("%+v", all)
	}
}

func textOf(events []Event) string {
	var all []string
	for _, e := range events {
		all = append(all, e.Text+e.Activity.Title)
	}
	return strings.Join(all, "\n")
}

// Work that was sent back and stopped before it began is still sent back.
func TestReworkThatNeverBegan(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	s := b.scripted(func(folder, text string, _ <-chan struct{}) string {
		put(t, folder, "a.txt", read(folder, "a.txt")+"more\n")
		return "Done."
	})
	_, first := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Count"}}))
	events := b.Rework(ctx, ReworkOrder{Run: first.ID, Note: "Keep it short", NotBefore: time.Now().Add(time.Hour)})
	id := (<-events).Job
	b.Stop(id)
	b.replay(events)
	if b.run(id).State != RunStopped || b.run(first.ID).Next != "" {
		t.Errorf("%+v", b.run(id))
	}
	_, again := b.last(b.Rework(ctx, ReworkOrder{Run: id}))
	if again.From != first.ID || again.Added != 2 || again.Note != "Keep it short" || !strings.Contains(s.told[1], "Keep it short") {
		t.Errorf("%+v", again)
	}
}

// A clean review leaves the merge for the user.
func TestFollow(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	answer := "Finding: low | a | bad"
	b.scripted(func(folder, text string, _ <-chan struct{}) string {
		if strings.HasPrefix(text, "You review") {
			return answer
		}
		put(t, folder, "new.txt", "new\n")
		return "Done."
	})
	then := Then{Review: true, Merge: true}
	_, run := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "New"}, Then: then}))
	until(t, "the refusal", func() bool { return strings.Contains(b.run(run.ID).Follow, "found something (1)") })
	if b.run(run.ID).State != RunFinished {
		t.Error("merged in spite of a finding")
	}
	answer = "No findings."
	_, next := b.last(b.Rework(ctx, ReworkOrder{Run: run.ID, Note: "Better", Then: then}))
	acceptReady(t, b.Head, next.ID)
	until(t, "the merge", func() bool { return b.run(run.ID).State == RunAccepted })
}

func acceptReady(t *testing.T, h *Head, id string) {
	t.Helper()
	var r Run
	until(t, "merge choice", func() bool {
		runs, _ := h.SavedRuns()
		for _, one := range runs {
			if one.ID == id {
				r = one
				return strings.Contains(r.Follow, "Accept")
			}
		}
		return false
	})
	if r.State != RunFinished {
		t.Fatal(r.State)
	}
	if _, _, err := h.Decide(t.Context(), id, r.Decision, true, "", nil); err != nil {
		t.Fatal(err)
	}
}
