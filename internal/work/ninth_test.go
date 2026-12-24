package work

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// What Marshal has merged for a run is no change outside a task; the user's own merge is.
func TestOwnMergesAreNoOutsideChanges(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	run := b.build("Say hello")
	if _, err := b.Accept(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	side := func(branch string) { // a branch with a commit, and one of trunk beside it
		b.git("checkout", "-q", "-b", branch)
		put(t, b.repo, branch+".txt", "x\n")
		b.git("add", "-A")
		b.git("commit", "-q", "-m", "on "+branch)
		b.git("checkout", "-q", "trunk")
	}
	side("mine")
	b.git("merge", "-q", "--no-ff", "-m", "Merge mine: by hand", "mine")
	side("theirs")
	brought, err := b.Bring(ctx, "theirs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Accept(ctx, brought.ID); err != nil {
		t.Fatal(err)
	}
	put(t, b.repo, "a.txt", "two\n")
	b.git("commit", "-q", "-am", "Merge "+run.Branch+": not a merge")
	sources, err := b.Sources(ctx)
	var titles []string
	for _, s := range sources {
		if s.Kind == "commit" {
			titles = append(titles, s.Title)
		}
	}
	if want := []string{"Merge " + run.Branch + ": not a merge", "Merge mine: by hand", "first"}; err != nil || !slices.Equal(titles, want) {
		t.Errorf("%q %v", titles, err)
	}
}

// A result that waits says that the try to go on with it failed or was cut off, but not
// that the user stopped it.
func TestFailedTryIsToldAtTheResult(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	run := b.build("Say hello")
	open := b.needs.Engine.Open
	b.needs.Engine.Open = func(context.Context, string, EngineChoice) (Session, error) {
		return nil, &Failure{Text: "The engine has no such model."}
	}
	if last := b.read(b.Rework(ctx, ReworkOrder{Run: run.ID, Note: "Louder"})); last.Kind != Failed {
		t.Fatalf("%+v", last)
	}
	if got := b.run(run.ID); got.Why != "The last try to go on with it failed: The engine has no such model." || got.State != RunFinished || got.Newer != "" {
		t.Errorf("%+v", got)
	}
	for why, want := range map[string]string{stoppedBefore: "", "Marshal was closed.": "The last try to go on with it was cut off: Marshal was closed."} {
		runs, _ := b.Runs() // the newest is the try
		_ = b.change(runs[0].ID, func(k *kept) { k.State, k.Why = RunStopped, why })
		if got := b.run(run.ID).Why; got != want {
			t.Errorf("%q: %q", why, got)
		}
	}
	b.needs.Engine.Open = open
	b.read(b.Rework(ctx, ReworkOrder{Run: run.ID, Note: "Louder"}))
	if got := b.run(run.ID); got.Why != "" || got.Newer == "" {
		t.Errorf("%+v", got)
	}
}

// Stopped work that changed nothing says so; its question stays unanswered until the end.
func TestStoppedAtAQuestion(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	stop, closing := make(chan struct{}), make(chan struct{})
	b.needs.Engine.Send = func(context.Context, Session, Message) <-chan Event {
		out := make(chan Event, 1)
		out <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Write?"}}
		go func() { <-stop; out <- Event{Kind: Failed, Text: "cancelled"}; close(out) }()
		return out
	}
	b.needs.Engine.Cancel = func(Session) error { close(stop); return nil }
	b.needs.Engine.Close = func(Session) { closing <- struct{}{}; <-closing }
	id := b.start(BuildOrder{Task: Task{Title: "Ask"}})
	until(t, "the question", func() bool { all := b.Jobs(); return len(all) == 1 && all[0].Question != nil })
	b.Stop(id)
	<-closing
	if all := b.Jobs(); len(all) != 1 || all[0].Question == nil {
		t.Errorf("it looks answered: %+v", all)
	}
	closing <- struct{}{}
	until(t, "the end", func() bool { return len(b.Jobs()) == 0 })
	run := b.run(id)
	if run.State != RunStopped || !run.Empty || run.Question != nil {
		t.Errorf("%+v", run)
	}
	k, _ := b.load(id)
	k.Empty = false // as an earlier version saved it
	_ = b.save(k)
	if !b.run(id).Empty {
		t.Error("an earlier one offers its work")
	}
	if _, err := b.Accept(ctx, id); err == nil {
		t.Error("nothing was merged as something")
	}
}

// What a killed Marshal left is told once as ended, a build and a review.
func TestKilledWorkIsToldAsEnded(t *testing.T) {
	b := newBench(t)
	run := b.build("Say hello")
	b.wait.Wait() // its own end is told
	var told []Happening
	b.needs.Happened = func(one Happening) { told = append(told, one) }
	k, _ := b.load(run.ID)
	k.State, k.Lock = Running, "gone"
	_ = b.save(k)
	b.run(run.ID)
	_ = b.change(run.ID, func(k *kept) { k.Reviewing, k.ReviewLock = true, "gone" })
	b.run(run.ID)
	b.run(run.ID)
	if len(told) != 2 || told[0] != (Happening{What: "build", Run: run.ID, Title: "Say hello", Text: closedWords, Chat: true}) || told[1].What != "review" || told[1].Text != closedWords {
		t.Errorf("%+v", told)
	}
	if text, err := b.receipt(run.ID); err != nil || !strings.Contains(text, closedWords) {
		t.Errorf("%s %v", text, err)
	}
}
