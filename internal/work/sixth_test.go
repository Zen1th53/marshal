package work

import (
	"context"
	"strings"
	"testing"
	"time"
)

func (b *bench) lastVersions() string {
	b.t.Helper()
	runs, err := b.Runs()
	if err != nil {
		b.t.Fatal(err)
	}
	var ids []string
	for _, r := range runs {
		if r.Newer == "" {
			ids = append(ids, r.ID)
		}
	}
	return strings.Join(ids, " ")
}

// A line that the user has committed is not lost unseen when a worker repairs a refused
// merge, also when the repair was stopped and another worker went on with it.
func TestRepairKeepsTheUsersLines(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	write, wait := "one\ntask\n", false
	s := b.scripted(func(folder, text string, stop <-chan struct{}) string {
		if strings.HasPrefix(text, "You review") {
			return "No findings."
		}
		if wait {
			<-stop
			return "Not ready."
		}
		put(t, folder, "a.txt", write)
		return "Done."
	})
	_, first := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Change a"}}))
	put(t, b.repo, "a.txt", "one\nmy own line\n")
	b.git("commit", "-q", "-am", "mine")
	if _, err := b.Accept(ctx, first.ID); err == nil {
		t.Fatal("no conflict")
	}

	wait = true
	events := b.Rework(ctx, ReworkOrder{Run: first.ID, Solve: true})
	until(t, "the repair", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.told) == 2 })
	b.StopAll()
	_, stopped := b.last(events)
	wait = false
	if stopped.State != RunStopped || !strings.Contains(s.text(1), "the user's own word") {
		t.Fatalf("%+v\n%s", stopped, s.text(1))
	}
	if b.run(first.ID).Newer != "" {
		t.Error("a stopped repair stands for the work before it")
	}

	// It goes on without a word of the conflict, and writes over the user's line.
	last, bad := b.last(b.Rework(ctx, ReworkOrder{Run: stopped.ID, Then: Then{Review: true, Merge: true}}))
	if told := s.text(2); !strings.Contains(told, "the user's own word") {
		t.Errorf("told %s", told)
	}
	if len(bad.Dropped) != 1 || bad.Dropped[0].Path != "a.txt" || len(bad.Dropped[0].Lines) != 1 || bad.Dropped[0].Lines[0] != "my own line" ||
		bad.State != RunFinished || !strings.Contains(bad.Why, "“my own line”") || !strings.Contains(last.Text, "a.txt") {
		t.Fatalf("%+v %+v", last, bad)
	}
	until(t, "the refusal", func() bool { return strings.Contains(b.run(bad.ID).Follow, "not merged by itself") })
	if !strings.Contains(s.text(3), "my own line") {
		t.Error("the reviewer does not know")
	}

	// Sent back, it learns what is missing.
	write = "one\nmy own line\ntask\n"
	_, good := b.last(b.Rework(ctx, ReworkOrder{Run: bad.ID}))
	if told := s.text(4); !strings.Contains(told, "my own line") || len(good.Dropped) != 0 || good.Why != "" {
		t.Errorf("%+v\n%s", good, told)
	}
	if _, err := b.Accept(ctx, good.ID); err != nil || b.git("show", "trunk:a.txt") != "one\nmy own line\ntask" {
		t.Error(err)
	}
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

// The user reads a review as sentences, and Marshal its findings.
func TestReviewIsReadable(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	put(t, b.repo, "stray.txt", "hi\n")
	b.says(func(string, EngineChoice) []Event {
		return []Event{{Kind: TextPiece, Text: "Finding: med"}, {Kind: Progress, Text: "Still there"}, {Kind: TextPiece, Text: "ium | stray.txt:1 | It is a stray file."},
			{Kind: Finished, Facts: Facts{Engine: "Script Engine", Model: "Model One"}}}
	})
	var events []Event
	for e := range b.ReviewChanges(ctx, Source{Kind: "folder", Title: "Mine"}, "", EngineChoice{Engine: "script"}, Mode{}) {
		events = append(events, e)
	}
	last := events[len(events)-1]
	if r := last.Review; r == nil || len(r.Findings) != 1 || r.Findings[0].Serious != "medium" || r.EngineID != "script" || r.Engine != "Script Engine" {
		t.Errorf("%+v", last)
	}
	text := ""
	for _, e := range events {
		if e.Kind == TextPiece {
			text += e.Text
		}
	}
	if text != "- stray.txt:1: It is a stray file. (medium)" {
		t.Errorf("%q", text)
	}
}

// The end of Marshal is not a stop by the user, and who works is known from the start.
func TestClosingIsNoStop(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(folder, text string, stop <-chan struct{}) string {
		if strings.Contains(text, "The task: Done") && !strings.HasPrefix(text, "You review") {
			put(t, folder, "new.txt", "new\n")
			return "Done."
		}
		<-stop
		return ""
	})
	_, done := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Done"}, Engine: EngineChoice{Engine: "script"}}))
	choice := EngineChoice{Engine: "script", Model: "one", Effort: "low"}
	read := func(events <-chan Event) (last Event) {
		for e := range events {
			last = e
		}
		return last
	}
	mine := b.Build(ctx, BuildOrder{Task: Task{Title: "Stopped"}, Engine: choice})
	until(t, "the worker", func() bool { all := b.Jobs(); return len(all) == 1 && all[0].With == choice })
	time.Sleep(50 * time.Millisecond)
	b.StopAll()
	if last := read(mine); !last.Stopped || last.Closed || last.Text != "" || b.run(last.Job).Why != "" {
		t.Errorf("%+v", last)
	}
	inner, cancel := context.WithCancel(ctx)
	build := b.Build(inner, BuildOrder{Task: Task{Title: "Closed"}, Engine: choice})
	plan := b.Plan(inner, PlanOrder{Text: "Closed", Engine: choice})
	review := b.Review(inner, ReviewOrder{Run: done.ID, Engine: choice})
	until(t, "all three", func() bool { return len(b.Jobs()) == 3 })
	b.Closing()
	cancel() // as a window does that is closed before the head
	for _, events := range []<-chan Event{plan, build, review} {
		if last := read(events); !last.Closed || !last.Stopped || !strings.HasPrefix(last.Text, "Marshal was closed") {
			t.Errorf("%+v", last)
		}
	}
	if why := b.run(done.ID).ReviewWhy; !strings.HasPrefix(why, "Marshal was closed") {
		t.Errorf("the review: %s", why)
	}
	runs, _ := b.Runs()
	if !strings.HasPrefix(runs[0].Why, "Marshal was closed") || runs[0].Ordered != choice {
		t.Errorf("%+v", runs[0])
	}
}
