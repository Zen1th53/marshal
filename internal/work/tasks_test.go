//go:build external

package work

import (
	"context"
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
	// The stopped worker left changes on this branch. Release them
	// before the next build can use it.
	next := b.Build(ctx, BuildOrder{Task: task})
	id := (<-next).Job
	until(t, "the branch reservation", func() bool {
		return strings.Contains(b.run(id).Waits, "accepted or declined")
	})
	if _, err := b.Decline(ctx, stopped); err != nil {
		t.Fatal(err)
	}
	declined := b.read(next).Job
	is(TaskWaits, declined)
	b.Decline(ctx, declined)
	is(TaskOpen, declined)

	merged := b.read(b.Build(ctx, BuildOrder{Task: task})).Job
	if _, err := b.Accept(ctx, merged); err != nil {
		t.Fatal(err)
	}
	is(TaskDone, merged)
	text, revision, _ := b.TasksText()
	b.SaveTasksText(text, revision)
	is(TaskDone, merged)

	b.SaveTasksText(strings.Replace(text, "in English", "in French", 1), revision)
	is(TaskOpen, "")
}

// One task can be added, changed, arranged and dropped, and a waiting one starts
// when the one before it is merged.
func TestTasksOneByOne(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(folder, text string, _ <-chan struct{}) string {
		put(t, folder, strings.ToLower(text[strings.Index(text, "The task: ")+10:][:3])+".txt", "x\n")
		return text
	})
	one, _ := b.AddTask(Task{Title: "One"})
	two, _ := b.AddTask(Task{Do: "Two of them"})
	three, _ := b.AddTask(Task{Title: "Three"})
	if err := b.Arrange(two.ID, []string{one.ID}, []string{"./a/", "b.go"}); err != nil {
		t.Fatal(err)
	}
	b.Arrange(three.ID, nil, []string{"a/x.go"})
	if err := b.Arrange(one.ID, []string{two.ID}, nil); err == nil {
		t.Error("two tasks wait for each other")
	}
	text, revision, _ := b.TasksText()
	b.SaveTasksText(text, revision) // what stands beside the tasks outlives the text
	list, _ := b.TaskList()
	if len(list) != 3 || !slices.Equal(list[1].After, []string{one.ID}) || !slices.Equal(list[1].Files, []string{"a/", "b.go"}) || !slices.Equal(list[1].Shares, []string{three.ID}) {
		t.Fatalf("%+v", list)
	}

	events := b.Build(ctx, BuildOrder{Task: two})
	id := (<-events).Job
	go b.replay(events)
	until(t, "the wait", func() bool { return strings.Contains(b.run(id).Waits, "“One”") })
	_, first := b.last(b.Build(ctx, BuildOrder{Task: one}))
	if b.run(id).Branch != "" {
		t.Error("it did not wait for the merge")
	}
	if _, err := b.Accept(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	until(t, "the second", func() bool { return b.run(id).State == RunFinished })
	run := b.run(id)
	if b.git("show", run.Branch+":one.txt") != "x" || !strings.Contains(run.Report, "Change only these files") {
		t.Errorf("not on top of the first: %+v", run)
	}

	three.Title = "Drei"
	if err := b.ChangeTask(three); err != nil {
		t.Error(err)
	}
	b.DropTask(two.ID)
	tasks, _ := b.Tasks()
	if len(tasks) != 2 || !tasks[1].Said.After(three.Said) { // none of its old words is left, so it is as new as they are
		t.Fatalf("%+v", tasks)
	}
	three.Said = tasks[1].Said
	if tasks[1] != three || b.DropTask(two.ID) == nil {
		t.Errorf("%+v", tasks)
	}
}

// A new plan adds to the list, also after the user edited it.
func TestPlanAddsToTheList(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.read(b.Plan(ctx, PlanOrder{Text: "Greet"}))
	text, revision, _ := b.TasksText()
	edited, err := b.SaveTasksText(strings.Replace(text, "in English", "in French", 1), revision)
	if err != nil {
		t.Fatal(err)
	}
	if last := b.read(b.Plan(ctx, PlanOrder{Text: "Greet again"})); last.Kind != Finished {
		t.Fatalf("%+v", last)
	}
	tasks, err := b.Tasks()
	if err != nil || len(tasks) != 2 || tasks[0] != edited[0] || !strings.Contains(tasks[1].Do, "in English") || tasks[1].ID == tasks[0].ID {
		t.Fatalf("%+v, %v", tasks, err)
	}

	// A list that cannot be read is not replaced.
	b.needs.Store.Save(Record{Kind: planKind, Key: planKey, Data: []byte("{")})
	if last := b.read(b.Plan(ctx, PlanOrder{Text: "Greet"})); last.Kind != Failed {
		t.Errorf("%+v", last)
	}
	if r, _, _ := b.needs.Store.Load(planKind, planKey); string(r.Data) != "{" {
		t.Error("the list was replaced")
	}
}
