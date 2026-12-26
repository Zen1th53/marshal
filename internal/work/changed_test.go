package work

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Work that was sent back is not offered any more, also while the new worker waits.
func TestSentBackIsNotOffered(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	run := b.build("Say hello")
	if run.Wants != WantsWord {
		t.Errorf("%+v", run)
	}
	events := b.Rework(ctx, ReworkOrder{Run: run.ID, Note: "Louder", NotBefore: time.Now().Add(time.Hour)})
	id := (<-events).Job
	if old := b.run(run.ID); old.Newer != id || old.Wants != "" {
		t.Errorf("%+v", old)
	}
	b.Stop(id)
	b.replay(events)
	if old := b.run(run.ID); old.Newer != "" || old.Wants != WantsWord {
		t.Errorf("after the stop %+v", old)
	}
	if _, err := b.Accept(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	// What is asked for after a merge is new work.
	events = b.Rework(ctx, ReworkOrder{Run: run.ID, Note: "More", NotBefore: time.Now().Add(time.Hour)})
	id = (<-events).Job
	if old := b.run(run.ID); old.Newer != "" || old.Wants != "" {
		t.Errorf("after the merge %+v", old)
	}
	b.Stop(id)
	b.replay(events)
}

// A worker that met a limit waits for the user until somebody goes on, does it anew or
// puts it aside.
func TestLimitWaitsForTheUser(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.says(func(folder string, c EngineChoice) []Event {
		if c.Engine == "full" {
			return []Event{{Kind: Failed, Text: "The limit is used up.", Limit: &Limit{}}}
		}
		put(t, folder, "b.txt", "whole\n")
		return []Event{{Kind: Finished}}
	})
	meet := func(title string) string {
		run := b.run(b.read(b.Build(ctx, BuildOrder{Task: Task{Title: title}, Engine: EngineChoice{Engine: "full"}})).Job)
		if run.Wants != WantsLimit {
			t.Errorf("%+v", run)
		}
		return run.ID
	}
	first := meet("Go on")
	if text, err := b.waiting(); err != nil || !strings.Contains(text, "met a usage limit") {
		t.Errorf("%s %v", text, err)
	}
	later := b.Rework(ctx, ReworkOrder{Run: first, NotBefore: time.Now().Add(time.Hour)})
	id := (<-later).Job
	if b.run(first).Wants != "" {
		t.Error("it waits beside the one that goes on")
	}
	b.Stop(id)
	b.replay(later)
	if b.run(first).Wants != WantsLimit {
		t.Error("nobody goes on, and it does not say so")
	}
	b.read(b.Rework(ctx, ReworkOrder{Run: first, Engine: EngineChoice{Engine: "full"}}))
	if runs, _ := b.Runs(); runs[0].Wants != WantsLimit || b.run(first).Wants != "" {
		t.Error("one work that met the limit twice does not wait once")
	}
	anew := meet("Anew")
	b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Anew"}, Engine: EngineChoice{Engine: "free"}}))
	aside := meet("Aside")
	if _, err := b.Decline(ctx, aside); err != nil {
		t.Fatal(err)
	}
	if b.run(anew).Wants != "" || b.run(aside).Wants != "" {
		t.Errorf("%+v\n%+v", b.run(anew), b.run(aside))
	}
}

// Everything that a window shows is told as changed, reading tells nothing, and who is
// told may read.
func TestChangesAreTold(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	var told atomic.Int64
	listen, leave := context.WithCancel(ctx)
	changed, other := b.Changed(listen), b.Changed(ctx)
	left := make(chan struct{})
	go func() {
		defer close(left)
		for range changed {
			b.Runs()
			b.TaskList()
			for _, j := range b.Jobs() {
				b.Steps(j.ID)
			}
			told.Add(1)
		}
	}()
	settled := func() int64 { // until nothing has come for a while
		for {
			was := told.Load()
			time.Sleep(200 * time.Millisecond)
			if told.Load() == was {
				return was
			}
		}
	}
	tells := func(what string, do func()) {
		t.Helper()
		before := settled()
		do()
		until(t, what, func() bool { return told.Load() > before })
	}
	open := make(chan struct{})
	b.scripted(func(folder, _ string, _ <-chan struct{}) string {
		<-open
		put(t, folder, "new.txt", "new\n")
		return "Done."
	})
	var id string
	tells("a start", func() { id = b.start(BuildOrder{Task: Task{Title: "New"}}) })
	tells("a talk", func() { b.Talk(id, false) })
	was := settled()
	b.Steps(id)
	b.Runs()
	if now := settled(); now != was {
		t.Errorf("reading was told as a change: %d, %d", was, now)
	}
	tells("an end", func() { close(open); until(t, "the end", func() bool { return b.run(id).State == RunFinished }) })
	tells("a decline", func() { b.Decline(ctx, id) })
	tells("a merge", func() { b.Accept(ctx, id) })
	tells("a task", func() { b.AddTask(Task{Title: "One"}) })

	b.says(func(string, EngineChoice) []Event {
		return []Event{{Kind: Asked, Question: Question{ID: "q", Text: "Write?"}}}
	})
	tells("a question", func() {
		id = b.start(BuildOrder{Task: Task{Title: "Ask"}})
		until(t, "the question", func() bool { return b.run(id).Question != nil || b.run(id).State != Running })
	})
	stop := make(chan struct{})
	b.needs.Engine.Send = func(context.Context, Session, Message) <-chan Event {
		out := make(chan Event, 1)
		out <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Write?"}}
		go func() { <-stop; out <- Event{Kind: Finished}; close(out) }()
		return out
	}
	b.needs.Engine.Cancel = func(Session) error { stop <- struct{}{}; return nil }
	id = b.start(BuildOrder{Task: Task{Title: "Interrupted"}, Talk: true})
	until(t, "the question", func() bool { return b.run(id).Question != nil })
	b.needs.Engine.Send = func(context.Context, Session, Message) <-chan Event {
		out := make(chan Event, 1)
		out <- Event{Kind: Finished}
		close(out)
		return out
	}
	tells("a question that words have cut off", func() {
		b.Say(id, "Not so", true)
		until(t, "its end", func() bool { return b.run(id).Question == nil })
	})
	b.StopAll()
	leave()
	<-left // its channel is closed
	if len(other) != 1 {
		t.Error("a second listener that has not looked has no signal")
	}
	b.AddTask(Task{Title: "Two"}) // nobody who has left is told
}

// The last step of a worker that only writes does not speak of its folder.
func TestTheLastStepIsNotOld(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	put(t, b.repo, "a.txt", "not committed\n")
	b.scripted(func(string, string, <-chan struct{}) string { return "Page after page." })
	var titles []string
	for e := range b.Build(ctx, BuildOrder{Task: Task{Title: "Write"}}) {
		if e.Kind == ActivityStep {
			titles = append(titles, e.Activity.Title)
		}
	}
	if len(titles) < 3 || !strings.HasPrefix(titles[0], "Starts from your last commit") || titles[len(titles)-1] != "The worker has begun" {
		t.Errorf("%q", titles)
	}
}

// Work has its name before it starts, and a worker's branch is not named to the user.
func TestNamesOfWork(t *testing.T) {
	for want, task := range map[string]Task{"Tea": {Title: " Tea ", Do: "Write"}, "Write it": {Do: "\nWrite it\nwell"}, "": {}} {
		if got := TitleOf(task); got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
	b, ctx := newBench(t), context.Background()
	run := b.build("Say hello")
	b.git("worktree", "remove", "--force", b.play.folders[len(b.play.folders)-1])
	b.git("branch", "-D", run.Branch)
	if _, err := b.Accept(ctx, run.ID); err == nil || strings.Contains(err.Error(), "marshal/") {
		t.Errorf("%v", err)
	}
}
