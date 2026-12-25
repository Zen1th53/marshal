package marshal

import (
	"context"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the journal says of the functions, the map and the memory; the turns are
// in take. Both windows come through here. The lines name no task and no memory,
// because the last ones go into a report about a problem; what names one stays in Here.

// note writes a line into the journal. A journal that cannot be written stops
// nothing.
func (r *root) note(kind, text string) { r.noteHere(kind, text, "") }

// noteHere also writes the line as only the windows show it, "" when it is the same.
func (r *root) noteHere(kind, text, here string) {
	_ = r.opened.Log(project.Line{Kind: kind, Text: text, Here: here})
}

// noted notes that something starts, and how it ended: what end says of its last
// event, "" for every other. named is what with the name of the task.
func noted[E any](r *root, kind, what, named string, in <-chan E, end func(E) string) <-chan E {
	r.noteHere(kind, what+" started.", named+" started.")
	r.underWay.Add(1)
	out := make(chan E)
	go func() {
		defer close(out)
		defer r.underWay.Add(-1)
		for e := range in {
			if how := end(e); how != "" {
				r.noteHere(kind, what+" "+how, named+" "+how)
			}
			out <- e
		}
	}()
	return out
}

func endOfWork(e work.Event) string {
	switch {
	case e.Kind == work.Failed:
		return "failed: " + e.Text
	case e.Kind == work.Finished && e.Closed:
		return "ended before it was done, because Marshal was closed."
	case e.Kind == work.Finished && e.Stopped:
		return "stopped."
	case e.Kind == work.Finished:
		return "finished."
	}
	return ""
}

func (r *root) plan(ctx context.Context, o work.PlanOrder) <-chan work.Event {
	return noted(r, "plan", "Plan", "Plan", r.work.Plan(ctx, o), endOfWork)
}

func (r *root) build(ctx context.Context, o work.BuildOrder) <-chan work.Event {
	return noted(r, "build", "Build", "Build"+named(work.TitleOf(o.Task)), r.work.Build(ctx, o), endOfWork)
}

func (r *root) review(ctx context.Context, o work.ReviewOrder) <-chan work.Event {
	return noted(r, "review", "Review", "Review"+named(r.titleOf(o.Run)), r.work.Review(ctx, o), endOfWork)
}

// rework lets a worker go on from what a run has.
func (r *root) rework(ctx context.Context, o work.ReworkOrder) <-chan work.Event {
	return noted(r, "build", "Build", "Build"+named(r.titleOf(o.Run)), r.work.Rework(ctx, o), endOfWork)
}

func (r *root) replan(ctx context.Context, o work.PlanOrder) <-chan work.Event {
	return noted(r, "plan", "Plan", "Plan", r.work.Replan(ctx, o), endOfWork)
}

func (r *root) design(ctx context.Context, o work.PlanOrder) <-chan work.Event {
	return noted(r, "plan", "Design", "Design", r.work.Design(ctx, o), endOfWork)
}

func (r *root) reviewPlan(ctx context.Context, c work.EngineChoice) <-chan work.Event {
	return noted(r, "review", "Review of the plan", "Review of the plan", r.work.ReviewPlan(ctx, c), endOfWork)
}

// noteOrdered notes what the chat ordered. What a click began is noted where the click
// comes in.
func (r *root) noteOrdered(h work.Happening) {
	if !h.Chat {
		return
	}
	kind, what := h.What, map[string]string{"plan": "Plan", "design": "Design", "build": "Build", "review": "Review", "check": "Test run",
		"merge": "Merge", "decline": "Putting aside"}[h.What]
	if kind == "design" {
		kind = "plan"
	}
	how := h.Text
	if h.Text == "started" || h.Text == "finished" || h.Text == "stopped" {
		how += "."
	}
	short := how
	if (kind == "merge" || kind == "decline") && strings.HasPrefix(how, "failed") {
		short = "failed." // the reason names files
	}
	r.noteHere(kind, what+" "+short, what+named(h.Title)+" "+how)
}

// check runs the tests of the project. That they finished does not say that they passed.
func (r *root) check(ctx context.Context, run string) <-chan work.Event {
	return noted(r, "check", "Test run", "Test run"+named(r.titleOf(run)), r.work.Check(ctx, work.CheckOrder{Run: run}), endOfWork)
}

// named is a title behind the word for what is done with it.
func named(title string) string {
	if title == "" {
		return ""
	}
	return " of “" + title + "”"
}

func (r *root) titleOf(run string) string {
	all, _ := r.work.Runs()
	for _, k := range all {
		if k.ID == run {
			return k.Task.Title
		}
	}
	return ""
}

func (r *root) accept(ctx context.Context, run string) (work.Delivery, error) {
	d, err := r.work.Accept(ctx, run)
	if d.Into != "" { // also with an error: then only the list of runs is behind
		r.noteHere("merge", "The work of a build was merged.", "The work"+named(r.titleOf(run))+" was merged into "+d.Into+".")
	} else if err != nil {
		r.noteHere("merge", "Merge failed.", "Merge"+named(r.titleOf(run))+" failed: "+err.Error()) // it names files
	}
	return d, err
}

func (r *root) decline(ctx context.Context, run string) (work.Delivery, error) {
	d, err := r.work.Decline(ctx, run)
	if d.Branch != "" { // as above
		r.noteHere("decline", "The work of a build was declined.", "The work"+named(r.titleOf(run))+" was declined.")
	} else if err != nil {
		r.noteHere("decline", "Declining failed.", "Declining"+named(r.titleOf(run))+" failed: "+err.Error())
	}
	return d, err
}

func (r *root) drawMap(ctx context.Context, wish string, who architecture.Worker) <-chan architecture.Event {
	return r.notedMap(ctx, "Map drawing", r.mapped.CreateWith(ctx, wish, r.workerNamed(who)))
}

func (r *root) readPart(ctx context.Context, part string, who architecture.Worker) <-chan architecture.Event {
	return r.notedMap(ctx, "Reading of a part", r.mapped.ReadPartWith(ctx, part, r.workerNamed(who)))
}

func (r *root) notedMap(ctx context.Context, what string, events <-chan architecture.Event) <-chan architecture.Event {
	return noted(r, "map", what, what, events, func(e architecture.Event) string {
		return endOfMap(ctx, e.Kind == architecture.KindFinished, e.Kind == architecture.KindFailed, e.Text)
	})
}

func (r *root) index(ctx context.Context) <-chan architecture.Progress {
	return noted(r, "map", "Index", "Index", r.mapped.Index(ctx), func(p architecture.Progress) string {
		return endOfMap(ctx, p.Finished, p.Failed, p.Text)
	})
}

func endOfMap(ctx context.Context, finished, failed bool, why string) string {
	switch {
	case finished:
		return "finished."
	case failed && ctx.Err() != nil:
		return "stopped."
	case failed:
		return "failed: " + why
	}
	return ""
}

// chooseMemory carries out the click on a memory that waits, as the window saw it; without
// a time as it is now.
func (r *root) chooseMemory(id, choice string, seen time.Time) error {
	err := r.noteMemory(id, map[string]string{"keep": "kept", "drop": "dropped"}[choice], func() error { return r.memory.ChooseSeen(id, choice, seen) })
	if err == nil { // the notice tells how many wait
		r.before.say(notice{id: earlierMemories})
	}
	return err
}

func (r *root) forgetMemory(id, why string, seen time.Time) error {
	return r.noteMemory(id, "forgotten", func() error { return r.memory.Forget(id, why, seen) })
}

// noteMemory does something with a memory. Its title is looked up before, because it can
// be gone afterwards.
func (r *root) noteMemory(id, how string, do func() error) error {
	title := r.titleOfMemory(id)
	err := do()
	if err == nil {
		here := ""
		if title != "" {
			here = "The memory “" + title + "” was " + how + "."
		}
		r.noteHere("memory", "A memory was "+how+".", here)
	}
	return err
}

func (r *root) titleOfMemory(id string) string {
	waiting, _ := r.memory.Waiting()
	for _, c := range waiting {
		if c.ID == id {
			return c.Title
		}
	}
	kept, _ := r.memory.Search("")
	for _, m := range kept {
		if m.ID == id {
			return m.Title
		}
	}
	return ""
}
