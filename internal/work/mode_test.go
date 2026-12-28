//go:build external

package work

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
)

// A run tells the permission mode of its own worker, also when it changes and after
// the end, and its stream tells it each time once.
func TestModeOfAWorker(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	goOn, first, second := make(chan struct{}), Mode{"auto", "Auto review"}, Mode{"full", "Full access"}
	var now atomic.Value
	now.Store(first)
	b.scripted(func(folder, _ string, _ <-chan struct{}) string {
		<-goOn
		put(t, folder, "a.txt", "two\n")
		return "Done."
	})
	b.needs.Engine.Mode = func(Session) Mode { return now.Load().(Mode) }
	events := b.Build(ctx, BuildOrder{Task: Task{Title: "Change a"}})
	id := (<-events).Job
	go b.replay(events)
	until(t, "the mode", func() bool { return b.run(id).Mode == first })
	until(t, "the saved mode", func() bool { k, _ := b.load(id); return k.Mode == first })
	if jobs := b.Jobs(); len(jobs) != 1 || jobs[0].Mode != first {
		t.Errorf("%+v", jobs)
	}
	now.Store(second)
	if r := b.run(id); r.Mode != second {
		t.Errorf("after the change %+v", r.Mode)
	}
	close(goOn)
	until(t, "the end", func() bool { return b.run(id).State == RunFinished })
	if r := b.run(id); r.Mode != second {
		t.Errorf("after the end %+v", r.Mode)
	}
	again, _ := b.Watch(ctx, id)
	var told []Mode
	for e := range again {
		if e.Kind == ModeIs {
			told = append(told, e.Mode)
		}
	}
	if !slices.Equal(told, []Mode{first, second}) {
		t.Errorf("the stream told %+v", told)
	}
}

// A worker runs in the mode of its order; without one in that of the settings for its
// engine, whatever the conversation has. The mode is known before the session is open.
func TestModeOfAnOrder(t *testing.T) {
	w, ctx := newTalks(t), context.Background()
	w.needs.Engine.Mode = func(s Session) Mode { all := w.opens(); return all[len(all)-1].Mode }
	plan, usual := Mode{"plan", "Plan"}, Mode{"claude-usual", "Usual"}
	claude := EngineChoice{Engine: "claude"}
	ran := func(events <-chan Event, want Mode) Run {
		t.Helper()
		told, id := Mode{}, ""
		for e := range events {
			if id = e.Job; e.Kind == ModeIs {
				told = e.Mode
			}
		}
		all := w.opens()
		if got := all[len(all)-1].Mode; got != want || told != want {
			t.Errorf("opened in %+v, told %+v, not %+v", got, told, want)
		}
		if all[len(all)-1].Role != Worker {
			return Run{}
		}
		r := w.run(id)
		if r.Mode != want {
			t.Errorf("%+v", r)
		}
		return r
	}
	one := ran(w.Build(ctx, BuildOrder{Task: Task{Title: "One"}, Engine: claude}), usual)
	two := ran(w.Build(ctx, BuildOrder{Task: Task{Title: "Two"}, Engine: claude, Mode: plan}), plan)
	ran(w.Rework(ctx, ReworkOrder{Run: two.ID}), plan)
	ran(w.Rework(ctx, ReworkOrder{Run: two.ID, Engine: EngineChoice{Engine: "codex"}}), Mode{"codex-usual", "Usual"})
	ran(w.Rework(ctx, ReworkOrder{Run: one.ID, Mode: plan}), plan)
	ran(w.Plan(ctx, PlanOrder{Text: "Plan it", Engine: claude, Mode: plan}), plan)
	ran(w.Design(ctx, PlanOrder{Text: "Design it", Engine: claude, Mode: plan}), plan)
	ran(w.Review(ctx, ReviewOrder{Run: one.ID, Engine: claude, Mode: plan}), plan)
	w.AddTask(Task{Title: "Task"})
	ran(w.ReviewPlan(ctx, claude, plan), plan)
	ran(w.ReviewChanges(ctx, Source{Kind: "commit", Key: w.git("rev-parse", "trunk")}, claude, plan), plan)

	// One that waits has its mode already, and keeps it when it is ordered again.
	w.needs.Rules = func() Rules { return Rules{AtOnce: 1} }
	w.taken["other"] = "claude"
	waiting, stop := context.WithCancel(ctx)
	events := w.Rework(waiting, ReworkOrder{Run: one.ID, Mode: plan})
	until(t, "the wait", func() bool { return len(w.Jobs()) == 1 && w.Jobs()[0].Waits != "" })
	id := w.Jobs()[0].ID
	until(t, "the saved run", func() bool { // a job is told of before its run is saved
		runs, _ := w.SavedRuns()
		return slices.ContainsFunc(runs, func(r Run) bool { return r.ID == id })
	})
	if j, r := w.Jobs()[0], w.run(id); j.Mode != plan || r.Mode != plan {
		t.Errorf("%+v %+v", j, r)
	}
	stop()
	for range events {
	}
	delete(w.taken, "other")
	ran(w.Rework(ctx, ReworkOrder{Run: id}), plan)
}
