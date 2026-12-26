//go:build external

package work

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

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
