package work

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/tools"
)

// start begins a build that nobody watches.
func (b *bench) start(o BuildOrder) string {
	events := b.Build(context.Background(), o)
	id := (<-events).Job
	go b.replay(events)
	return id
}

// An ended worker's own session goes on in its folder, with the user in it; when the
// engine has forgotten it, a new session there gets the report.
func TestSessionIsOpenedAgain(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	s := b.scripted(func(folder, text string, _ <-chan struct{}) string {
		put(t, folder, "a.txt", read(folder, "a.txt")+"more\n")
		return "First report."
	})
	forgotten := false
	open := b.needs.Engine.OpenFor
	b.needs.Engine.OpenFor = func(ctx context.Context, o Opening) (Session, error) {
		if o.Resume != "" && forgotten {
			return nil, &Failure{Text: "gone", Gone: true}
		}
		return open(ctx, o)
	}
	b.needs.Engine.Key = func(Session) string { return "key" }
	_, first := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Count"}}))
	if !first.Reopens {
		t.Fatalf("%+v", first)
	}
	events := b.Rework(ctx, ReworkOrder{Run: first.ID, Same: true, Talk: true, Note: "And now this"})
	id := (<-events).Job
	go b.replay(events)
	until(t, "the wait for words", func() bool { all, _ := b.Steps(id); return strings.Contains(textOf(all), "waits for your words") })
	if o := s.opened[1]; o.Resume != "key" || o.Folder != s.opened[0].Folder {
		t.Errorf("%+v", o)
	}
	if told := s.told[1]; !strings.Contains(told, "And now this") || strings.Contains(told, "First report.") || strings.Contains(told, "The task:") {
		t.Errorf("told %s", told)
	}
	b.Talk(id, false)
	until(t, "the end", func() bool { return b.run(id).State == RunFinished })
	first, second := b.run(first.ID), b.run(id)
	if first.Reopens || !second.Reopens || first.Added != 1 || second.Added != 2 || first.Newer != id || b.git("rev-parse", first.Branch) != first.Commit {
		t.Errorf("%+v\n%+v", first, second)
	}

	forgotten = true
	_, third := b.last(b.Rework(ctx, ReworkOrder{Run: id, Same: true}))
	if last := s.opened[2]; last.Resume != "" || last.Folder != s.opened[0].Folder || !strings.Contains(s.told[2], "First report.") || third.Added != 3 {
		t.Errorf("%+v %+v", last, third)
	}
	if _, err := b.Accept(ctx, third.ID); err != nil || b.run(third.ID).Reopens {
		t.Error(err)
	}
}

// A paused worker keeps its session, takes no place, and goes on in it.
func TestPause(t *testing.T) {
	b := newBench(t)
	begun := make(chan string, 9)
	s := b.scripted(func(_, text string, stop <-chan struct{}) string {
		begun <- text
		if strings.HasPrefix(text, "You do") && strings.Contains(text, "The task: Long") {
			<-stop
		}
		return "Done."
	})
	b.needs.Rules = func() Rules { return Rules{AtOnce: 1, Silent: 1} }
	id := b.start(BuildOrder{Task: Task{Title: "Long"}})
	<-begun
	if err := b.Pause(id); err != nil || b.Pause(id) != nil {
		t.Fatal(err)
	}
	if r := b.run(id); !r.Paused || r.State != Running || r.Waits == "" {
		t.Errorf("%+v", r)
	}
	other := b.start(BuildOrder{Task: Task{Title: "Other"}})
	until(t, "the other one", func() bool { return b.run(other).State == RunFinished })
	if len(s.told) != 2 || b.run(id).State != Running {
		t.Errorf("it did not rest: %q", s.told)
	}
	if n := b.ResumeAll(); n != 1 {
		t.Errorf("%d", n)
	}
	until(t, "the end", func() bool { return b.run(id).State == RunFinished })
	if len(s.opened) != 2 || !strings.Contains(s.told[2], "had paused you") {
		t.Errorf("%q", s.told)
	}
	if b.Pause(id) == nil {
		t.Error("an ended worker was paused")
	}

	// Before its start, with words, and stopped while it rests.
	b.needs.Rules = func() Rules { return Rules{} }
	soon := time.Now().Add(300 * time.Millisecond)
	late := b.start(BuildOrder{Task: Task{Title: "Late"}, NotBefore: soon})
	b.PauseAll()
	time.Sleep(time.Until(soon) + 100*time.Millisecond)
	if r := b.run(late); r.Branch != "" || !r.Paused {
		t.Errorf("%+v", r)
	}
	b.Say(late, "Use one file", true)
	b.Resume(late)
	until(t, "the late one", func() bool { return b.run(late).State == RunFinished })
	if all := s.texts(); !strings.Contains(all, "Use one file") {
		t.Error(all)
	}
	third := b.start(BuildOrder{Task: Task{Title: "Long too"}})
	until(t, "the third", func() bool { return strings.Contains(s.texts(), "Long too") })
	b.Pause(third)
	b.Stop(third)
	until(t, "the stop", func() bool { return b.run(third).State == RunStopped })
}

// Work that comes after a merge waits for it, says why it still waits, and does not
// start when the work before it is put aside.
func TestBuildAfterAMerge(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	findings := make(chan string, 9)
	b.scripted(func(folder, text string, _ <-chan struct{}) string {
		if strings.HasPrefix(text, "You review") {
			return <-findings
		}
		put(t, folder, oneLine(text[strings.Index(text, "The task: ")+10:], 100)[:3]+".txt", "x\n")
		return "Done."
	})
	one := b.build("One")
	two := b.start(BuildOrder{Task: Task{Title: "Two"}, AfterRun: one.ID})
	until(t, "the wait", func() bool { return strings.Contains(b.run(two).Waits, "“One” is merged") })
	go b.replay(b.Review(ctx, ReviewOrder{Run: one.ID, Merge: true}))
	findings <- "Finding: low | One.txt:1 | short"
	b.wake()
	until(t, "the reason", func() bool { b.wake(); return strings.Contains(b.run(two).Waits, "the review found something (1)") })
	if _, err := b.Accept(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	until(t, "the second", func() bool { return b.run(two).State == RunFinished })
	if b.git("show", b.run(two).Branch+":One.txt") != "x" {
		t.Error("not on top of the first")
	}
	three := b.start(BuildOrder{Task: Task{Title: "Three"}, AfterRun: two})
	until(t, "the wait", func() bool { return b.run(three).Waits != "" })
	b.Decline(ctx, two)
	b.wake()
	until(t, "the end", func() bool { return b.run(three).State == RunFailed })
	if r := b.run(three); !strings.Contains(r.Why, "put aside") || r.Branch != "" {
		t.Errorf("%+v", r)
	}
	if last, r := b.last(b.Rework(ctx, ReworkOrder{Run: three})); last.Kind != Finished || r.State != RunFinished {
		t.Errorf("the user cannot start it after all: %+v", last)
	}
}

// A review that the end of Marshal cut off goes on once at the next start, with its
// merge; one that the user stopped does not.
func TestReviewGoesOnAfterARestart(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	hang, reviews := true, make(chan struct{}, 9)
	b.scripted(func(folder, text string, stop <-chan struct{}) string {
		if !strings.HasPrefix(text, "You review") {
			put(t, folder, "new.txt", "new\n")
			return "Done."
		}
		reviews <- struct{}{}
		if hang {
			<-stop
		}
		return "No findings."
	})
	run := b.build("New")
	review := func(h *Head) {
		events := h.Review(ctx, ReviewOrder{Run: run.ID, Merge: true})
		go b.replay(events)
		<-reviews
	}
	again := func() *Head {
		h := New()
		h.Connect(b.needs)
		return h
	}
	review(b.Head)
	b.StopAll()
	until(t, "the stop", func() bool { return len(b.Jobs()) == 0 })
	if n := b.ResumeReviews(); n != 0 {
		t.Error("a review that the user stopped goes on")
	}
	review(b.Head)
	b.Head.Close()
	second := again()
	if n := second.ResumeReviews(); n != 1 || second.ResumeReviews() != 0 {
		t.Errorf("%d", n)
	}
	<-reviews
	second.Close()
	third := again()
	if third.ResumeReviews() != 0 {
		t.Error("it goes on for ever")
	}
	review(third)
	third.Close()
	hang = false
	last := again()
	defer last.Close()
	last.ResumeReviews()
	until(t, "the merge", func() bool { k, _ := last.load(run.ID); return k.State == RunAccepted })
}

// The computer stays awake while an engine works, not while a worker is paused.
func TestAwake(t *testing.T) {
	b := newBench(t)
	var on atomic.Bool
	b.awake.Start = func() func() { on.Store(true); return func() { on.Store(false) } }
	b.scripted(func(_, _ string, stop <-chan struct{}) string { <-stop; return "" })
	id := b.start(BuildOrder{Task: Task{Title: "Long"}})
	until(t, "the work", on.Load)
	b.Pause(id)
	until(t, "the rest", func() bool { return !on.Load() })
	b.Resume(id)
	until(t, "the work again", on.Load)
	b.Stop(id)
	until(t, "the end", func() bool { return b.run(id).State == RunStopped && !on.Load() })
}

// The advice goes by the runs of this project and changes nothing.
func TestAdviceOfRuns(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.says(func(folder string, _ EngineChoice) []Event {
		put(t, folder, "a.txt", "two\n")
		return []Event{{Kind: Finished, Facts: Facts{Engine: "Played", Duration: 20 * time.Minute}}}
	})
	for range 5 {
		b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "One"}}))
	}
	a, err := b.Advice()
	if err != nil || a.Minutes != 30 || a.Engine != "" || a.EngineWhy == "" || !strings.Contains(a.MinutesWhy, "last 5 workers") {
		t.Errorf("%+v %v", a, err)
	}
}

// The chat reads what waits and what happened, gets a receipt for every order, claims a
// task, and finds the review of the user's own changes, also after a restart.
func TestChatLooksThingsUp(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	b.scripted(func(folder, text string, stop <-chan struct{}) string {
		switch {
		case strings.HasPrefix(text, "You review"):
			return "Finding: low | a.txt:1 | short"
		case strings.HasPrefix(text, "You plan"):
			return "Task: Alpha\nDo: a"
		case strings.Contains(text, "Endless"):
			<-stop
		}
		put(t, folder, "a.txt", "two\n")
		return strings.Repeat("word ", 300) + "the very end"
	})
	b.needs.Engines = func() []Named { return []Named{{"played", "Played"}} }
	h := b.Head
	tool := func(name string, args map[string]any) string {
		t.Helper()
		call := tools.Call{}
		for k, v := range args {
			call[k], _ = json.Marshal(v)
		}
		for _, one := range h.tools() {
			if one.Name == name {
				text, err := one.Run(ctx, call)
				if err != nil {
					return "error: " + err.Error()
				}
				return text
			}
		}
		t.Fatalf("no tool %s", name)
		return ""
	}
	id := func(answer string) string {
		_, after, _ := strings.Cut(answer, "Its id is ")
		return strings.TrimSuffix(after, ".")
	}
	has := func(got string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%q is not in %s", want, got)
			}
		}
	}
	has(tool("work_status", map[string]any{"only": "waiting"}), "Nothing waits")
	plan := id(tool("work_plan", map[string]any{"order": "Do a"}))
	until(t, "the plan", func() bool { all, _ := b.Tasks(); return len(all) == 1 && len(b.Jobs()) == 0 })
	has(tool("work_receipt", map[string]any{"id": plan}), "the plan “Do a” started", "the plan “Do a” finished")
	has(tool("work_receipt", map[string]any{"id": "nothing"}), "error: There is no order")

	tasks, _ := b.Tasks()
	task := tasks[0].ID
	tool("work_task", map[string]any{"do": "claim", "task": task})
	b.Arrange(task, nil, []string{"a.txt"})
	has(tool("work_build", map[string]any{"task": task}), "error: You have claimed")
	has(tool("work_status", nil), "you do it yourself")
	if open, _ := b.openTasks(); len(open) != 0 {
		t.Error("a claimed task is given to a planner")
	}
	tool("work_task", map[string]any{"do": "release", "task": task})
	run := id(tool("work_build", map[string]any{"task": task}))
	until(t, "the build", func() bool { return b.run(run).State == RunFinished })
	has(tool("work_result", nil), "the very end", "It has no review")
	has(tool("work_status", map[string]any{"only": "waiting"}), "“Alpha” (run "+run+")")
	has(tool("work_task", map[string]any{"do": "claim", "task": task}), "error: A worker")

	long := id(tool("work_build", map[string]any{"order": "Endless"}))
	has(tool("work_status", map[string]any{"only": "engines"}), "- played: Played", "Endless")
	has(tool("work_pause", map[string]any{"run": long}), "is paused")
	has(tool("work_wait", map[string]any{"run": long}), "paused by the user")
	has(tool("work_status", map[string]any{"only": "waiting"}), "is paused by the user")
	has(tool("work_pause", map[string]any{"go_on": true}), "goes on")
	has(tool("work_status", map[string]any{"only": "advice"}), "no advice on the time")

	put(t, b.repo, "a.txt", "mine\n")
	own := id(tool("work_review", map[string]any{"own": true}))
	until(t, "the review", func() bool { all, _ := b.ReviewsOfChanges(); return len(all) == 1 && all[0].ID == own })
	b.Close()
	h = New()
	h.Connect(b.needs)
	defer h.Close()
	has(tool("work_status", nil), "Reviews of the user's own changes", "low a.txt:1: short")
	has(tool("work_status", map[string]any{"only": "events"}), "plan “Do a” finished", "review “Changes in no commit yet” started")
}

// What the user has stopped stays stopped, also when Marshal is closed before the engine
// has ended.
func TestStopAndQuit(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	begun := make(chan struct{}, 9)
	b.scripted(func(folder, text string, stop <-chan struct{}) string {
		if !strings.HasPrefix(text, "You review") {
			put(t, folder, "new.txt", "new\n")
			return "Done."
		}
		begun <- struct{}{}
		<-stop
		time.Sleep(200 * time.Millisecond)
		return ""
	})
	run := b.build("New")
	go b.replay(b.Review(ctx, ReviewOrder{Run: run.ID, Merge: true}))
	<-begun
	b.StopAll()
	b.Close()
	next := New()
	next.Connect(b.needs)
	defer next.Close()
	if n := next.ResumeReviews(); n != 0 {
		t.Error("a review that the user stopped goes on")
	}
	if k, _ := next.load(run.ID); k.ReviewWhy != "The review was stopped." {
		t.Errorf("%q", k.ReviewWhy)
	}
}

// Two orders at once never share a folder, and a session that could not be opened now
// can be opened later.
func TestSessionIsNotLostOrShared(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	s := b.scripted(func(string, string, <-chan struct{}) string { return "Done." })
	var used atomic.Bool
	open := b.needs.Engine.OpenFor
	b.needs.Engine.OpenFor = func(ctx context.Context, o Opening) (Session, error) {
		if used.Load() {
			return nil, &Failure{Text: "The limit is used up.", Limit: &Limit{}}
		}
		return open(ctx, o)
	}
	b.needs.Engine.Key = func(Session) string { return "key" }
	first := b.build("Count")
	used.Store(true)
	_, failed := b.last(b.Rework(ctx, ReworkOrder{Run: first.ID, Same: true}))
	if failed.State != RunFailed || !failed.Reopens {
		t.Fatalf("%+v", failed)
	}
	used.Store(false)
	one, two := b.Rework(ctx, ReworkOrder{Run: failed.ID, Same: true}), b.Rework(ctx, ReworkOrder{Run: failed.ID, Same: true})
	b.last(one)
	b.last(two)
	s.mu.Lock()
	defer s.mu.Unlock()
	x, y := s.opened[1], s.opened[2]
	if x.Folder == y.Folder || (x.Resume == "") == (y.Resume == "") {
		t.Errorf("%+v\n%+v", x, y)
	}
}

// Work that comes after work without a change does not wait for ever.
func TestAfterNothing(t *testing.T) {
	b := newBench(t)
	b.scripted(func(string, string, <-chan struct{}) string { return "Nothing to do." })
	empty := b.build("Empty")
	id := b.start(BuildOrder{Task: Task{Title: "Next"}, AfterRun: empty.ID})
	until(t, "the end", func() bool { return b.run(id).State == RunFailed })
	if why := b.run(id).Why; !strings.Contains(why, "changed nothing") {
		t.Error(why)
	}
}

// Neither a used-up limit nor a repair counts in the comparison of engines.
func TestAdviceIsFair(t *testing.T) {
	b := newBench(t)
	add := func(engine string, n int, r Run) {
		for range n {
			r.ID, r.Branch, r.Ordered.Engine, r.Started = newID(), "b", engine, time.Now()
			b.save(kept{Run: r, Choice: r.Ordered})
		}
	}
	add("good", 5, Run{State: RunAccepted, Through: true})
	add("good", 5, Run{State: RunAccepted, Next: "x", Limit: &Limit{}}) // merged with what went on from it
	add("good", 5, Run{State: RunAccepted, From: "x", Through: true})
	add("bad", 5, Run{State: RunDeclined, Through: true})
	if a, err := b.Advice(); err != nil || a.Engine != "good" || !strings.Contains(a.EngineWhy, "5 times out of 5") {
		t.Errorf("%+v %v", a, err)
	}
}
