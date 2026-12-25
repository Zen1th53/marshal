package work

import (
	"context"
	"slices"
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
