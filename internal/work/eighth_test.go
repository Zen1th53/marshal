package work

import (
	"context"
	"strings"
	"testing"
	"time"
)

// start begins a build that nobody watches.
func (b *bench) start(o BuildOrder) string {
	events := b.Build(context.Background(), o)
	id := (<-events).Job
	go b.replay(events)
	return id
}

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

// A paused worker keeps its session, takes no place, and goes on in it.
func TestPause(t *testing.T) {
	b := newBench(t)
	begun := make(chan string, 9)
	s := b.scripted(func(_, text string, stop <-chan struct{}) string {
		begun <- text
		if strings.HasPrefix(text, "You do") && strings.Contains(text, "The task: Long") {
			<-stop
		}
		return "Done."
	})
	b.needs.Rules = func() Rules { return Rules{AtOnce: 1, Silent: 1} }
	id := b.start(BuildOrder{Task: Task{Title: "Long"}})
	<-begun
	if err := b.Pause(id); err != nil || b.Pause(id) != nil {
		t.Fatal(err)
	}
	if r := b.run(id); !r.Paused || r.State != Running || r.Waits == "" {
		t.Errorf("%+v", r)
	}
	other := b.start(BuildOrder{Task: Task{Title: "Other"}})
	until(t, "the other one", func() bool { return b.run(other).State == RunFinished })
	if len(s.told) != 2 || b.run(id).State != Running {
		t.Errorf("it did not rest: %q", s.told)
	}
	if n := b.ResumeAll(); n != 1 {
		t.Errorf("%d", n)
	}
	until(t, "the end", func() bool { return b.run(id).State == RunFinished })
	if len(s.opened) != 2 || !strings.Contains(s.told[2], "had paused you") {
		t.Errorf("%q", s.told)
	}
	if b.Pause(id) == nil {
		t.Error("an ended worker was paused")
	}

	// Before its start, with words, and stopped while it rests.
	b.needs.Rules = func() Rules { return Rules{} }
	soon := time.Now().Add(300 * time.Millisecond)
	late := b.start(BuildOrder{Task: Task{Title: "Late"}, NotBefore: soon})
	b.PauseAll()
	time.Sleep(time.Until(soon) + 100*time.Millisecond)
	if r := b.run(late); r.Branch != "" || !r.Paused {
		t.Errorf("%+v", r)
	}
	b.Say(late, "Use one file", true)
	b.Resume(late)
	until(t, "the late one", func() bool { return b.run(late).State == RunFinished })
	if all := s.texts(); !strings.Contains(all, "Use one file") {
		t.Error(all)
	}
	third := b.start(BuildOrder{Task: Task{Title: "Long too"}})
	until(t, "the third", func() bool { return strings.Contains(s.texts(), "Long too") })
	b.Pause(third)
	b.Stop(third)
	until(t, "the stop", func() bool { return b.run(third).State == RunStopped })
}

// Work that comes after a merge waits for it, says why it still waits, and does not
// start when the work before it is put aside.
func TestBuildAfterAMerge(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	findings := make(chan string, 9)
	b.scripted(func(folder, text string, _ <-chan struct{}) string {
		if strings.HasPrefix(text, "You review") {
			return <-findings
		}
		put(t, folder, oneLine(text[strings.Index(text, "The task: ")+10:], 100)[:3]+".txt", "x\n")
		return "Done."
	})
	one := b.build("One")
	two := b.start(BuildOrder{Task: Task{Title: "Two"}, AfterRun: one.ID})
	until(t, "the wait", func() bool { return strings.Contains(b.run(two).Waits, "“One” is merged") })
	go b.replay(b.Review(ctx, ReviewOrder{Run: one.ID, Merge: true}))
	findings <- "Finding: low | One.txt:1 | short"
	b.wake()
	until(t, "the reason", func() bool { b.wake(); return strings.Contains(b.run(two).Waits, "the review found something (1)") })
	if _, err := b.Accept(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	until(t, "the second", func() bool { return b.run(two).State == RunFinished })
	if b.git("show", b.run(two).Branch+":One.txt") != "x" {
		t.Error("not on top of the first")
	}
	three := b.start(BuildOrder{Task: Task{Title: "Three"}, AfterRun: two})
	until(t, "the wait", func() bool { return b.run(three).Waits != "" })
	b.Decline(ctx, two)
	b.wake()
	until(t, "the end", func() bool { return b.run(three).State == RunFailed })
	if r := b.run(three); !strings.Contains(r.Why, "put aside") || r.Branch != "" {
		t.Errorf("%+v", r)
	}
	if last, r := b.last(b.Rework(ctx, ReworkOrder{Run: three})); last.Kind != Finished || r.State != RunFinished {
		t.Errorf("the user cannot start it after all: %+v", last)
	}
}

// A review that the end of Marshal cut off goes on once at the next start, with its
// merge; one that the user stopped does not.
func TestReviewGoesOnAfterARestart(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	hang, reviews := true, make(chan struct{}, 9)
	b.scripted(func(folder, text string, stop <-chan struct{}) string {
		if !strings.HasPrefix(text, "You review") {
			put(t, folder, "new.txt", "new\n")
			return "Done."
		}
		reviews <- struct{}{}
		if hang {
			<-stop
		}
		return "No findings."
	})
	run := b.build("New")
	review := func(h *Head) {
		events := h.Review(ctx, ReviewOrder{Run: run.ID, Merge: true})
		go b.replay(events)
		<-reviews
	}
	again := func() *Head {
		h := New()
		h.Connect(b.needs)
		return h
	}
	review(b.Head)
	b.StopAll()
	until(t, "the stop", func() bool { return len(b.Jobs()) == 0 })
	if n := b.ResumeReviews(); n != 0 {
		t.Error("a review that the user stopped goes on")
	}
	review(b.Head)
	b.Head.Close()
	second := again()
	if n := second.ResumeReviews(); n != 1 || second.ResumeReviews() != 0 {
		t.Errorf("%d", n)
	}
	<-reviews
	second.Close()
	third := again()
	if third.ResumeReviews() != 0 {
		t.Error("it goes on for ever")
	}
	review(third)
	third.Close()
	hang = false
	last := again()
	defer last.Close()
	last.ResumeReviews()
	until(t, "the merge", func() bool { k, _ := last.load(run.ID); return k.State == RunAccepted })
}
