package work

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/work/plan"
	"github.com/Zen1th53/marshal/internal/work/review"
)

// Every text for an engine asks for the language of the user's order, and names none.
func TestLanguageOfTheOrder(t *testing.T) {
	for name, text := range map[string]string{
		"plan":   plan.Brief("X"),
		"build":  brief(Task{Title: "X", Do: "Y", Done: "Z"}),
		"review": review.Brief("X", "Y", "Z", "", nil, ""),
	} {
		if !strings.Contains(text, "Write in the language of the user's order") {
			t.Errorf("%s does not ask for the language: %s", name, text)
		}
		if strings.Contains(text, "English") {
			t.Errorf("%s names a language: %s", name, text)
		}
	}
}

// A merged task is done and offers no Build, also after the plan was saved again.
func TestTaskList(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.read(b.Plan(ctx, PlanOrder{Text: "Greet"}))
	is := func(state TaskState, run, into string) Task {
		t.Helper()
		list, err := b.TaskList()
		if err != nil || len(list) != 1 || list[0].State != state || list[0].Run != run || list[0].Into != into {
			t.Fatalf("%+v, %v, not %s of %q", list, err, state, run)
		}
		return list[0].Task
	}
	task := is(TaskOpen, "", "")

	b.play.hang = true
	var stopped string
	for e := range b.Build(ctx, BuildOrder{Task: task}) {
		stopped = e.Job
		switch e.Kind {
		case Asked:
			is(TaskRunning, e.Job, "")
			b.Answer(e.Job, "q", "y")
		case TextPiece:
			b.Stop(e.Job)
		}
	}
	is(TaskOpen, stopped, "")

	b.play.hang = false
	declined := b.read(b.Build(ctx, BuildOrder{Task: task})).Job
	is(TaskWaits, declined, "")
	b.Decline(ctx, declined)
	is(TaskOpen, declined, "")

	merged := b.read(b.Build(ctx, BuildOrder{Task: task})).Job
	if _, err := b.Accept(ctx, merged); err != nil {
		t.Fatal(err)
	}
	is(TaskDone, merged, "trunk")
	text, _ := b.TasksText()
	b.SaveTasksText(text)
	is(TaskDone, merged, "trunk")

	b.SaveTasksText(strings.Replace(text, "in English", "in French", 1))
	is(TaskOpen, "", "")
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
		again := New() // the next start
		again.Connect(b.needs)
		if mode, notes := again.FromEarlier("auto", branches); mode != "manual" || len(notes) != want || slices.Contains(notes, "") {
			t.Errorf("%q %q, not %d notes", mode, notes, want)
		}
	}
	tell(2, "old/one")
	tell(0, "old/one")
	tell(1, "old/one", "old/two")
	tell(0, "old/one", "old/two")
}
