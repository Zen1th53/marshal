package work

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A merged task is done and offers no Build, also after the plan was saved again.
func TestTaskList(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.read(b.Plan(ctx, PlanOrder{Text: "Greet"}))
	is := func(state TaskState, run string) Task {
		t.Helper()
		list, err := b.TaskList()
		if err != nil || len(list) != 1 || list[0].State != state || list[0].Run != run {
			t.Fatalf("%+v, %v, not %s of %q", list, err, state, run)
		}
		return list[0].Task
	}
	task := is(TaskOpen, "")

	b.play.hang = true
	var stopped string
	for e := range b.Build(ctx, BuildOrder{Task: task}) {
		stopped = e.Job
		switch e.Kind {
		case Asked:
			is(TaskRunning, e.Job)
			b.Answer(e.Job, "q", "y")
		case TextPiece:
			b.Stop(e.Job)
		}
	}
	is(TaskOpen, stopped)

	b.play.hang = false
	declined := b.read(b.Build(ctx, BuildOrder{Task: task})).Job
	is(TaskWaits, declined)
	b.Decline(ctx, declined)
	is(TaskOpen, declined)

	merged := b.read(b.Build(ctx, BuildOrder{Task: task})).Job
	if _, err := b.Accept(ctx, merged); err != nil {
		t.Fatal(err)
	}
	is(TaskDone, merged)
	text, _ := b.TasksText()
	b.SaveTasksText(text)
	is(TaskDone, merged)

	b.SaveTasksText(strings.Replace(text, "in English", "in French", 1))
	is(TaskOpen, "")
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

// What an earlier Marshal left is told once, and what is new is still told.
func TestEarlierIsToldOnce(t *testing.T) {
	b := newBench(t)
	tell := func(want int, branches ...string) {
		t.Helper()
		var runs []EarlierRun
		for _, branch := range branches {
			runs = append(runs, EarlierRun{ID: branch, Branches: []string{branch}})
		}
		if a := b.next().TakeEarlier(context.Background(), Earlier{Mode: "auto", Auto: runs}); len(a.Notes) != want || slices.Contains(a.Notes, "") {
			t.Errorf("%q, not %d notes", a.Notes, want)
		}
	}
	tell(2, "old/one")
	tell(0, "old/one")
	tell(1, "old/one", "old/two")
	tell(0, "old/one", "old/two")
}
