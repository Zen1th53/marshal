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

// Tries that met a limit and were gone on with are earlier versions, whatever became of
// the last one, and an hour that is past is not told as one to come.
func TestOneTryIsThereOnce(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	over := time.Now().Add(time.Hour)
	b.says(func(folder string, _ EngineChoice) []Event {
		put(t, folder, "half.txt", "half\n")
		return []Event{{Kind: Failed, Text: "It is free again at 02:36.", Limit: &Limit{Until: over}}}
	})
	_, first := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Page"}}))
	_, second := b.last(b.Rework(ctx, ReworkOrder{Run: first.ID}))
	_, third := b.last(b.Rework(ctx, ReworkOrder{Run: second.ID}))
	if b.lastVersions() != third.ID || third.Wants != WantsLimit || !strings.Contains(third.Why, "02:36") {
		t.Errorf("%s %+v", b.lastVersions(), third)
	}
	_ = b.change(third.ID, func(k *kept) { k.Limit.Until = time.Now().Add(-time.Minute) })
	if r := b.run(third.ID); r.Why != limitOver || r.Wants != WantsLimit {
		t.Errorf("%+v", r)
	}
	b.Decline(ctx, third.ID)
	if b.lastVersions() != third.ID || b.run(first.ID).State != RunDeclined || b.run(second.ID).State != RunDeclined {
		t.Errorf("after the decline %+v", b.run(first.ID))
	}
}

// A merge that the user's own open changes hold up is nothing for a worker, and is not
// taken for the conflict of an earlier try.
func TestOwnChangesAreNothingToRepair(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.play.write = func(folder string) { put(t, folder, "a.txt", "worker\n") }
	run := b.build("Change a")
	_ = b.change(run.ID, func(k *kept) { k.Conflict = []string{"a.txt"} })
	put(t, b.repo, "a.txt", "mine\n")
	if _, err := b.Accept(ctx, run.ID); err == nil || !strings.Contains(err.Error(), "No worker can repair that") || len(b.run(run.ID).Conflict) != 0 {
		t.Errorf("%v %+v", err, b.run(run.ID))
	}
	b.git("checkout", "-q", "a.txt")
	if _, err := b.Accept(ctx, run.ID); err != nil {
		t.Error(err)
	}
}

// A design comes with the end of its stream, and is kept with the words it was ordered in.
func TestDesignIsThere(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(string, string, <-chan struct{}) string { return "Two pages, one list." })
	last := b.read(b.Design(ctx, PlanOrder{Text: "A small shop"}))
	if g, _ := b.Goal(); last.Design != "Two pages, one list." || g.Design != last.Design || g.DesignFor != "A small shop" {
		t.Errorf("%+v %+v", last, g)
	}
	b.SaveNotes("", "")
	if g, _ := b.Goal(); g.DesignFor != "" {
		t.Errorf("%+v", g)
	}
}

// Repaired work that is declined does not bring back the version that could not be merged.
func TestDeclinedRepairEndsTheWork(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.play.write = func(folder string) { put(t, folder, "a.txt", "worker\n") }
	run := b.build("Change a")
	put(t, b.repo, "a.txt", "mine\n")
	b.git("commit", "-q", "-am", "mine")
	if _, err := b.Accept(ctx, run.ID); err == nil || len(b.run(run.ID).Conflict) != 1 {
		t.Fatalf("%v", err)
	}
	_, mended := b.last(b.Rework(ctx, ReworkOrder{Run: run.ID, Solve: true}))
	if _, err := b.Decline(ctx, mended.ID); err != nil {
		t.Fatal(err)
	}
	if old := b.run(run.ID); old.State != RunDeclined || old.Wants != "" {
		t.Errorf("%+v", old)
	}
}
