//go:build external

package work

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A worker that the end of Marshal cut off waits for the user until somebody goes on, does
// it anew or puts it aside; one that the user stopped does not.
func TestCutOffWaitsForTheUser(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(folder, _ string, stop <-chan struct{}) string {
		put(t, folder, "half.txt", "half\n")
		<-stop
		return "Not ready."
	})
	hangs := func(title string) string {
		id := b.start(BuildOrder{Task: Task{Title: title}})
		until(t, "the work", func() bool { return b.run(id).Branch != "" })
		return id
	}
	mine := hangs("Mine")
	b.Stop(mine)
	until(t, "the stop", func() bool { return b.run(mine).State == RunStopped })
	if r := b.run(mine); r.Closed || r.Wants != "" {
		t.Errorf("%+v", r)
	}

	// restart is another Marshal over the same records. A kill leaves them as they stood.
	restart := func(kill bool) {
		needs := b.needs
		before, _ := needs.Store.List(runKind)
		b.Close()
		for _, r := range before {
			if kill {
				needs.Store.Save(r)
			}
		}
		b.Head = New()
		b.Connect(needs)
		t.Cleanup(b.Close)
	}
	killed := hangs("Killed")
	waits := b.start(BuildOrder{Task: Task{Title: "Waits"}, NotBefore: time.Now().Add(time.Hour)})
	until(t, "the wait", func() bool { return b.run(waits).Waits != "" })
	restart(true)
	for _, id := range []string{killed, waits} {
		if r := b.run(id); r.State != RunStopped || !r.Closed || r.Wants != WantsCut {
			t.Errorf("%+v", r)
		}
	}
	text, err := b.waiting()
	if err != nil || strings.Count(text, "Marshal was closed before it was done") != 2 || !strings.Contains(text, "stopped before it changed anything") {
		t.Errorf("%s %v", text, err)
	}

	b.scripted(func(string, string, <-chan struct{}) string { return "Done." })
	_, on := b.last(b.Rework(ctx, ReworkOrder{Run: killed}))
	if r := b.run(killed); r.Wants != "" || r.Newer != on.ID || on.Wants != WantsWord {
		t.Errorf("%+v\n%+v", r, on)
	}
	if d, err := b.Decline(ctx, waits); err != nil || d.Branch != "" || b.run(waits).Wants != "" {
		t.Errorf("%+v %v", d, err)
	}

	// Closed in order, it is the same; what was to go on with a result is told of there.
	later := b.start(BuildOrder{Task: Task{Title: "Later"}, NotBefore: time.Now().Add(time.Hour)})
	again := (<-b.Rework(ctx, ReworkOrder{Run: on.ID, NotBefore: time.Now().Add(time.Hour)})).Job
	until(t, "the waits", func() bool { return b.run(later).Waits != "" && b.run(again).Waits != "" })
	restart(false)
	if r := b.run(later); r.Wants != WantsCut {
		t.Errorf("%+v", r)
	}
	if r := b.run(on.ID); r.Wants != WantsWord || !strings.Contains(r.Why, "cut off") || b.run(again).Wants != "" {
		t.Errorf("%+v\n%+v", r, b.run(again))
	}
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
	// The same words on a different branch do not resume this task.
	task := b.run(anew).Task
	other := task
	other.Head = "elsewhere"
	other.Reference = ""
	build := func(task Task) {
		t.Helper()
		if last := b.read(b.Build(ctx, BuildOrder{Task: task, Engine: EngineChoice{Engine: "free"}})); last.Kind != Finished {
			t.Fatal(last)
		}
	}
	build(other)
	if b.run(anew).Wants != WantsLimit {
		t.Fatal("a different branch cleared the limit")
	}
	build(task)
	aside := meet("Aside")
	if _, err := b.Decline(ctx, aside); err != nil {
		t.Fatal(err)
	}
	if b.run(anew).Wants != "" || b.run(aside).Wants != "" {
		t.Errorf("%+v\n%+v", b.run(anew), b.run(aside))
	}
}
