package work

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/git"
)

// says lets the engine answer each message with these events.
func (b *bench) says(answer func(folder string, c EngineChoice) []Event) {
	type session struct {
		folder string
		choice EngineChoice
	}
	b.needs.Engine = Engine{
		OpenFor: func(_ context.Context, o Opening) (Session, error) { return session{o.Folder, o.Engine}, nil },
		Send: func(_ context.Context, s Session, _ Message) <-chan Event {
			all := answer(s.(session).folder, s.(session).choice)
			out := make(chan Event, len(all))
			for _, e := range all {
				out <- e
			}
			close(out)
			return out
		},
		Cancel: func(Session) error { return nil },
		Close:  func(Session) {},
	}
}

// What is between Base and Commit is the work of a run, also after its merge, for a
// branch that was brought in, and for a run that an earlier version has saved.
func TestBaseOfARun(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	first := b.git("rev-parse", "trunk")
	b.play.write = func(folder string) { put(t, folder, "hello.txt", folder) }
	run := b.build("Say hello")
	put(t, b.repo, "b.txt", "mine\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "mine")
	if _, err := b.Accept(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	run = b.run(run.ID)
	if run.Base != first || b.git("diff", "--name-only", run.Base, run.Commit) != "hello.txt" {
		t.Errorf("%+v", run)
	}
	again := b.read(b.Rework(ctx, ReworkOrder{Run: run.ID, Note: "Once more"})).Job
	if now := b.run(again); now.Base != b.git("rev-parse", "trunk") {
		t.Errorf("after the merge it began from %+v", now)
	}

	b.git("branch", "-q", "own", run.Commit)
	b.git("reset", "-q", "--hard", first)
	if own, err := b.Bring(ctx, "own"); err != nil || own.Base != first || b.run(own.ID).Base != first {
		t.Errorf("%+v %v", own, err)
	}
	b.needs.Store.Save(Record{Kind: runKind, Key: "old", Data: []byte(`{"ID":"old","State":"accepted","Commit":"c","Top":"t","Base":"abc"}`)})
	if old := b.run("old"); old.Base != "abc" {
		t.Errorf("%+v", old)
	}
}

// All that an engine tells of its steps reaches the stream, and is there after a restart.
func TestWhatAnEngineTells(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	helper := Activity{ID: "h", Title: "Look for tests", State: ActivityStarted, Helper: true}
	inner := Activity{ID: "i", Title: "Read", State: ActivityDone, Of: "h"}
	command := Activity{ID: "c", Title: "go test", State: ActivityFailed, Took: 3 * time.Second, Output: "FAIL\n", Cut: true, Why: "It ended with 1."}
	question := Question{ID: "q", Text: "Run it?\nFirst\nThen", Plan: "# First\n- Then", Reason: "To see the tests", Choices: []Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "Leave it", No: true}}}
	todo := []Step{{"Read", ActivityDone}, {"Write", ActivityWaits}}
	ended := Activity{ID: "h", State: ActivityDone, Helper: true}
	b.says(func(string, EngineChoice) []Event {
		return []Event{{Kind: ToDo, Steps: todo[:1]}, {Kind: ToDo, Steps: todo}, {Kind: ActivityStep, Activity: helper}, {Kind: ActivityStep, Activity: inner},
			{Kind: ActivityStep, Activity: ended}, {Kind: ActivityStep, Activity: command}, {Kind: Asked, Question: question}, {Kind: Finished}}
	})
	b.needs.Engine.Answer = func(Session, string, string) error { return nil }
	var lists [][]Step
	var got Activity
	id := ""
	for e := range b.Build(ctx, BuildOrder{Task: Task{Title: "Test"}}) {
		id = e.Job
		switch {
		case e.Kind == Helpers:
			lists = append(lists, e.Steps)
		case e.Kind == ActivityStep && e.Activity.ID == "c":
			got = e.Activity
		case e.Kind == Asked:
			if time.Since(e.Question.At) > time.Minute {
				t.Errorf("asked at %v", e.Question.At)
			}
			if e.Question.At = question.At; !reflect.DeepEqual(e.Question, question) {
				t.Errorf("%+v", e.Question)
			}
		}
	}
	want := [][]Step{{{"Look for tests", ActivityStarted}}, {{"Look for tests", ActivityDone}}}
	if !reflect.DeepEqual(lists, want) || got != command {
		t.Errorf("%+v %+v", lists, got)
	}

	next := New() // the next start
	next.Connect(b.needs)
	defer next.Close()
	kept, err := next.Steps(id)
	is := func(what func(Event) bool) bool { return slices.ContainsFunc(kept, what) }
	if err != nil || !is(func(e Event) bool { return e.Activity == command }) || !is(func(e Event) bool { return e.Activity == inner }) ||
		!is(func(e Event) bool { return e.Activity.Title == "Asked you: Run it?" }) ||
		!is(func(e Event) bool { return e.Kind == ToDo && reflect.DeepEqual(e.Steps, todo) }) ||
		!is(func(e Event) bool { return e.Kind == Helpers && reflect.DeepEqual(e.Steps, want[1]) }) {
		t.Errorf("%+v %v", kept, err)
	}
}

// A worker that prints without end fills neither the memory nor the store.
func TestOutputIsBounded(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.says(func(string, EngineChoice) (all []Event) {
		for i := range 200 {
			id := string(rune('A' + i))
			all = append(all, Event{Kind: ActivityStep, Activity: Activity{ID: id, Title: "print " + id, State: ActivityDone, Output: strings.Repeat("я", 40<<10) + id}})
		}
		return append(all, Event{Kind: Finished})
	})
	id := b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Print"}})).Job
	size, last := 0, Event{}
	for _, e := range b.job(id).events {
		size += len(e.Activity.Output)
		if strings.HasPrefix(e.Activity.Title, "print ") {
			last = e
		}
	}
	if end := string(rune('A' + 199)); size > mostPrinted || size < mostPrinted/4 || !last.Activity.Cut || !strings.HasSuffix(last.Activity.Output, end) {
		t.Errorf("%d bytes in the memory", size)
	}
	r, _, _ := b.needs.Store.Load(stepsKind, id)
	kept, err := b.Steps(id)
	printed := 0
	for _, e := range kept {
		if strings.HasPrefix(e.Activity.Title, "print ") {
			printed++
		}
	}
	if err != nil || len(r.Data) > 200<<10 || printed != 200 {
		t.Errorf("%d bytes in the store, %d commands, %v", len(r.Data), printed, err)
	}
}

// A run that failed at a limit says so, and goes on with another engine, or later.
func TestLimit(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	until, full := time.Now().Add(time.Hour).Round(0), "one"
	b.says(func(folder string, c EngineChoice) []Event {
		if c.Engine == full {
			put(t, folder, "a.txt", "half\n")
			return []Event{{Kind: Failed, Text: "The limit is used up.", Limit: &Limit{Until: until}}}
		}
		put(t, folder, "b.txt", "whole\n")
		return []Event{{Kind: Finished}}
	})
	last := b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Do"}, Engine: EngineChoice{Engine: "one"}}))
	run := b.run(last.Job)
	if last.Limit == nil || run.State != RunFailed || run.Limit == nil || !run.Limit.Until.Equal(until) || run.Limit.Engine != "one" {
		t.Fatalf("%+v %+v", last, run)
	}
	other := b.run(b.read(b.Rework(ctx, ReworkOrder{Run: run.ID, Engine: EngineChoice{Engine: "two"}})).Job)
	if other.State != RunFinished || other.Limit != nil || other.Files != 2 {
		t.Errorf("with another engine %+v", other)
	}
	later := b.Rework(ctx, ReworkOrder{Run: run.ID, NotBefore: until})
	id := (<-later).Job
	if r := b.run(id); !strings.HasPrefix(r.Waits, "Waits until") {
		t.Errorf("it does not wait: %+v", r)
	}
	b.Stop(id)
	b.replay(later)

	// Also when the engine does not even open.
	b.needs.Engine.OpenFor = func(context.Context, Opening) (Session, error) {
		return nil, &Failure{Text: "The limit is used up.", Limit: &Limit{Model: true}}
	}
	if r := b.run(b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Do"}})).Job); r.Limit == nil || !r.Limit.Model || r.Limit.Engine != "played" {
		t.Errorf("%+v", r)
	}
}

// What is found stays in the list also when another command is chosen.
func TestFoundTestCommands(t *testing.T) {
	b := newBench(t)
	if all := b.TestCommands(); len(all) != 0 {
		t.Errorf("%q", all)
	}
	put(t, b.repo, "go.mod", "module x\n")
	put(t, b.repo, "Makefile", "test:\n\ttrue\n")
	b.needs.Rules = func() Rules { return Rules{TestCommand: "my own"} }
	if all := b.TestCommands(); !slices.Equal(all, []string{"go test ./...", "make test"}) || b.CheckCommand() != "my own" {
		t.Errorf("%q %q", all, b.CheckCommand())
	}
}

func TestRepository(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	asked, number := 0, 7
	b.askPull = func(context.Context, string) (int, bool) { asked++; return number, true }
	put(t, b.repo, "a.txt", "one\ntwo\n")
	put(t, b.repo, "new.txt", "new\n")
	if r, there := b.Repository(ctx); !there || r.Commit == "" || r != (Repository{Branch: "trunk", Commit: r.Commit, Dirty: 2, Added: 1}) {
		t.Errorf("%+v", r)
	}
	if b.PullRequest(ctx) != 0 || asked != 0 {
		t.Error("GitHub was asked about a repository that is only here")
	}
	b.git("remote", "add", "origin", "nowhere")
	b.PullRequest(ctx)
	number = 8
	if b.PullRequest(ctx) != 7 || asked != 1 {
		t.Errorf("asked %d times", asked)
	}
	if r, _ := b.Repository(ctx); r.PullRequest != 7 {
		t.Errorf("%+v", r)
	}
	b.git("checkout", "-q", "-b", "other")
	if r, _ := b.Repository(ctx); r.Branch != "other" || r.PullRequest != 0 || b.PullRequest(ctx) != 8 {
		t.Errorf("%+v", r)
	}
	b.git("checkout", "-q", "--detach")
	if r, there := b.Repository(ctx); !there || r.Branch != "" || r.Commit == "" || r.PullRequest != 0 || b.PullRequest(ctx) != 0 {
		t.Errorf("%+v", r)
	}

	fresh := New()
	fresh.Connect(Needs{Folder: t.TempDir()})
	if r, there := fresh.Repository(ctx); there || r != (Repository{}) {
		t.Errorf("%+v", r)
	}
	git.Run(ctx, fresh.needs.Folder, "init", "-q", "-b", "begin")
	if r, there := fresh.Repository(ctx); !there || r != (Repository{Branch: "begin"}) {
		t.Errorf("%+v", r)
	}
}

// Another project in the same Marshal: the head of the first is closed, a new one is
// connected, and what was in the first is there when it is opened again.
func TestAnotherProject(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.play.hang = true
	events := b.Build(ctx, BuildOrder{Task: Task{Title: "Say hello"}})
	id := ""
	for e := range events {
		if id = e.Job; e.Kind == Asked {
			b.Answer(e.Job, "q", "y")
		}
		if e.Kind == TextPiece {
			go b.Close()
		}
	}
	b.Close()

	folder := filepath.Join(filepath.Dir(b.repo), "second")
	os.Mkdir(folder, 0o700)
	git.Run(ctx, folder, "init", "-q", "-b", "main")
	put(t, folder, "z.txt", "z\n")
	git.Run(ctx, folder, "add", "-A")
	git.Run(ctx, folder, "commit", "-q", "-m", "z")
	b.play.hang = false
	open := func(folder string, store Store) *bench {
		needs := b.needs
		needs.Folder, needs.Store = folder, store
		other := &bench{Head: New(), t: t, repo: folder, play: b.play}
		other.Connect(needs)
		t.Cleanup(other.Close)
		return other
	}
	second := open(folder, memory())
	if run := second.build("There"); run.State != RunFinished || run.Into != "main" {
		t.Errorf("%+v", run)
	}
	second.Close()
	if run := open(b.repo, b.needs.Store).run(id); run.State != RunStopped || b.git("show", run.Branch+":hello.txt") != "hello" {
		t.Errorf("%+v", run)
	}
}

// A new to-do list does not break a sentence, the lists of a very long run are kept,
// and the word that a command is silent is no sign of life.
func TestListsBesideTheText(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	todo := []Step{{"Write", ActivityStarted}}
	b.says(func(string, EngineChoice) []Event {
		all := []Event{{Kind: ToDo, Steps: todo}, {Kind: TextPiece, Text: "All is "}, {Kind: ToDo, Steps: todo}, {Kind: Progress, Text: "It is silent."}, {Kind: TextPiece, Text: "done."}}
		for i := range 60 {
			all = append(all, Event{Kind: ActivityStep, Activity: Activity{ID: string(rune('A' + i)), Title: strings.Repeat("x", 8<<10), State: ActivityDone}})
		}
		return append(all, Event{Kind: Finished})
	})
	run := b.run(b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Do"}})).Job)
	kept, err := b.Steps(run.ID)
	if run.Report != "All is done." || err != nil || kept[0].Activity.ID != "marshal-cut" ||
		!slices.ContainsFunc(kept, func(e Event) bool { return e.Kind == ToDo && reflect.DeepEqual(e.Steps, todo) }) {
		t.Errorf("%q, %d steps, %v", run.Report, len(kept), err)
	}

	quiet, asked := make(chan Event), make(chan struct{})
	b.needs.Engine.Send = func(context.Context, Session, Message) <-chan Event { close(asked); return quiet }
	events := b.Build(ctx, BuildOrder{Task: Task{Title: "Do"}})
	id := (<-events).Job
	go b.replay(events)
	<-asked
	j := b.job(id)
	long := time.Now().Add(-time.Hour)
	j.mu.Lock()
	j.heard = long
	j.mu.Unlock()
	quiet <- Event{Kind: Progress, Text: "It is silent."}
	quiet <- Event{Kind: Progress, Text: "It is silent."} // the first one is through then
	j.mu.Lock()
	if !j.heard.Equal(long) {
		t.Error("it counts as a sign of life")
	}
	j.mu.Unlock()
	quiet <- Event{Kind: Finished}
	until(t, "the end", func() bool { return b.run(id).State == RunFinished })
}
