//go:build external

package work

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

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
