//go:build external

package work

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// A worker that met a limit goes on with the account that the user chose, and what comes
// after it stays there, until another account or another engine is chosen.
func TestAnotherAccount(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.says(nil) // it is told below, because it goes by the account
	b.needs.Engine.Key = func(Session) string { return "key" }
	var opened []Opening
	open := b.needs.Engine.OpenFor
	b.needs.Engine.OpenFor = func(ctx context.Context, o Opening) (Session, error) {
		opened = append(opened, o)
		return open(ctx, o)
	}
	b.needs.Engine.Send = func(ctx context.Context, s Session, m Message) <-chan Event {
		out := make(chan Event, 1)
		if opened[len(opened)-1].Account == "" {
			out <- Event{Kind: Failed, Text: "The limit is used up.", Limit: &Limit{}}
		} else {
			put(t, opened[len(opened)-1].Folder, "a.txt", time.Now().String())
			out <- Event{Kind: Finished}
		}
		close(out)
		return out
	}
	first := b.run(b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Do"}, Engine: EngineChoice{Engine: "one"}})).Job)
	if first.Wants != WantsLimit || first.Account != "" {
		t.Fatalf("%+v", first)
	}
	again := func(o ReworkOrder) Run {
		t.Helper()
		return b.run(b.read(b.Rework(ctx, o)).Job)
	}
	moved := again(ReworkOrder{Run: first.ID, Account: "second", Same: true})
	if moved.State != RunFinished || moved.Account != "second" || moved.Ordered.Engine != "one" || opened[1].Resume != "" || b.run(first.ID).Wants != "" {
		t.Errorf("%+v %+v", moved, opened[1])
	}

	// Stopped while it waits, it keeps the account for the one that takes its place.
	later := b.Rework(ctx, ReworkOrder{Run: first.ID, Account: "third", NotBefore: time.Now().Add(time.Hour)})
	waits := (<-later).Job
	b.Stop(waits)
	b.replay(later)
	third := again(ReworkOrder{Run: waits})
	same := again(ReworkOrder{Run: moved.ID, Note: "more", Same: true})
	usual := again(ReworkOrder{Run: moved.ID, Note: "more", Account: "one"})
	other := again(ReworkOrder{Run: moved.ID, Note: "more", Engine: EngineChoice{Engine: "two"}})
	got := []string{third.Account, same.Account, usual.Account, other.Account}
	if want := []string{"third", "second", "one", ""}; !slices.Equal(got, want) {
		t.Errorf("%q, not %q", got, want)
	}
	if opened[3].Resume != "key" {
		t.Errorf("the session of the same account is not opened again: %+v", opened[3])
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

func TestMissingAccount(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	first := b.build("Start")
	open := b.needs.Engine.OpenFor
	b.needs.Engine.OpenFor = func(ctx context.Context, o Opening) (Session, error) {
		if o.Account != "available" {
			return nil, &Failure{Text: "The chosen account is gone.", AccountGone: true}
		}
		return open(ctx, o)
	}
	last := b.read(b.Rework(ctx, ReworkOrder{Run: first.ID, Note: "Continue", Account: "missing"}))
	run := b.run(last.Job)
	if last.Kind != Failed || !last.AccountGone || !run.AccountGone || run.Account != "missing" || run.Wants != WantsAccount || run.Limit != nil {
		t.Fatalf("%+v %+v", last, run)
	}
	next := b.run(b.read(b.Rework(ctx, ReworkOrder{Run: run.ID, Account: "available"})).Job)
	if next.State != RunFinished || next.AccountGone || next.Account != "available" || b.run(run.ID).Wants != "" {
		t.Fatalf("%+v", next)
	}
}
