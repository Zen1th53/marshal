//go:build external

package work

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// A result that waits says that the try to go on with it failed or was cut off, but not
// that the user stopped it.
func TestFailedTryIsToldAtTheResult(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	run := b.build("Say hello")
	open := b.needs.Engine.OpenFor
	b.needs.Engine.OpenFor = func(context.Context, Opening) (Session, error) {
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
	b.needs.Engine.OpenFor = open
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
	if len(told) != 2 || told[0] != (Happening{Run: run.ID, What: "build", Title: "Say hello", Text: closedWords, Chat: true}) || told[1].What != "review" || told[1].Text != closedWords {
		t.Errorf("%+v", told)
	}
	if text, err := b.receipt(run.ID); err != nil || !strings.Contains(text, closedWords) {
		t.Errorf("%s %v", text, err)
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

// What is kept of a worker's and a reviewer's words has no marks and no paths of their folders.
func TestReportIsPlain(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.needs.Engine.Send = func(ctx context.Context, s Session, m Message) <-chan Event {
		folder := s.(*playedSession).folder
		text := fmt.Sprintf("I wrote `hello` in [hello.txt](%s/hello.txt:1), beside %s/a.txt.", folder, b.repo)
		if strings.HasPrefix(m.Text, "You review") {
			text = fmt.Sprintf("Finding: low | %s/hello.txt:1 | `hello` is **short**", folder)
		} else {
			put(t, folder, "hello.txt", "hello\n")
		}
		out := make(chan Event, 2)
		out <- Event{Kind: TextPiece, Text: text}
		out <- Event{Kind: Finished}
		close(out)
		return out
	}
	run := b.build("Say hello")
	if run.Report != "I wrote hello in hello.txt:1, beside a.txt." {
		t.Errorf("report %q", run.Report)
	}
	b.read(b.Review(ctx, ReviewOrder{Run: run.ID}))
	if r := b.run(run.ID).Review; r == nil || len(r.Findings) != 1 || r.Findings[0] != (Finding{"hello.txt:1", "hello is short", "low"}) {
		t.Errorf("review %+v", r)
	}
}
