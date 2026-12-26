//go:build external

package work

import (
	"context"
	"strings"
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

// Work that was sent back is there once, in its last version.
func TestOneWorkIsThereOnce(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	n := 0
	b.scripted(func(folder, _ string, _ <-chan struct{}) string {
		n++
		put(t, folder, "new.txt", strings.Repeat("x\n", n))
		return "Done."
	})
	_, first := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "New"}}))
	_, second := b.last(b.Rework(ctx, ReworkOrder{Run: first.ID, Note: "More"}))
	_, third := b.last(b.Rework(ctx, ReworkOrder{Run: second.ID, Note: "More"}))
	if b.lastVersions() != third.ID || b.run(first.ID).Newer != third.ID || b.run(second.ID).Newer != third.ID {
		t.Errorf("%s", b.lastVersions())
	}
	b.Decline(ctx, third.ID)
	if b.lastVersions() != third.ID+" "+second.ID || b.run(first.ID).Newer != second.ID || !strings.Contains(b.run(second.ID).Why, "was declined") {
		t.Errorf("after the decline %s", b.lastVersions())
	}
	if _, err := b.Accept(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if b.run(first.ID).State != RunAccepted || b.run(first.ID).Newer != second.ID || b.run(second.ID).Newer != "" {
		t.Errorf("after the merge %+v", b.run(first.ID))
	}
	// What is ordered after the merge is new work, and the merged one stays.
	_, fourth := b.last(b.Rework(ctx, ReworkOrder{Run: second.ID, Note: "Even more"}))
	b.Accept(ctx, fourth.ID)
	if b.run(second.ID).Newer != "" || b.run(fourth.ID).State != RunAccepted {
		t.Errorf("%+v", b.run(second.ID))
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
