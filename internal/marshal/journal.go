package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the journal says of the functions, the map and the memory; the turns are
// in take. Both windows come through here. The lines name no task and no memory,
// because the last ones go into a report about a problem.

// note writes a line into the journal. A journal that cannot be written stops
// nothing.
func (r *root) note(kind, text string) { _ = r.opened.Log(project.Line{Kind: kind, Text: text}) }

// noted notes that something starts, and how it ended: what end says of its last
// event, "" for every other.
func noted[E any](r *root, kind, what string, in <-chan E, end func(E) string) <-chan E {
	r.note(kind, what+" started.")
	return relay(in, func(e E) E {
		if how := end(e); how != "" {
			r.note(kind, what+" "+how)
		}
		return e
	})
}

func endOfWork(e work.Event) string {
	switch {
	case e.Kind == work.Failed:
		return "failed: " + e.Text
	case e.Kind == work.Finished && e.Stopped:
		return "stopped."
	case e.Kind == work.Finished:
		return "finished."
	}
	return ""
}

func (r *root) plan(ctx context.Context, o work.PlanOrder) <-chan work.Event {
	return noted(r, "plan", "Plan", r.work.Plan(ctx, o), endOfWork)
}

func (r *root) build(ctx context.Context, o work.BuildOrder) <-chan work.Event {
	return noted(r, "build", "Build", r.work.Build(ctx, o), endOfWork)
}

func (r *root) review(ctx context.Context, o work.ReviewOrder) <-chan work.Event {
	return noted(r, "review", "Review", r.work.Review(ctx, o), endOfWork)
}

func (r *root) accept(ctx context.Context, run string) (work.Delivery, error) {
	d, err := r.work.Accept(ctx, run)
	if d.Into != "" { // also with an error: then only the list of runs is behind
		r.note("merge", "The work of a build was merged.")
	} else if err != nil {
		r.note("merge", "Merge failed: "+err.Error())
	}
	return d, err
}

func (r *root) decline(ctx context.Context, run string) (work.Delivery, error) {
	d, err := r.work.Decline(ctx, run)
	if d.Branch != "" { // as above
		r.note("merge", "The work of a build was declined.")
	} else if err != nil {
		r.note("merge", "Declining failed: "+err.Error())
	}
	return d, err
}

func (r *root) drawMap(ctx context.Context, wish string) <-chan architecture.Event {
	return noted(r, "map", "Map drawing", r.mapped.Create(ctx, wish), func(e architecture.Event) string {
		return endOfMap(ctx, e.Kind == architecture.KindFinished, e.Kind == architecture.KindFailed, e.Text)
	})
}

func (r *root) index(ctx context.Context) <-chan architecture.Progress {
	return noted(r, "map", "Index", r.mapped.Index(ctx), func(p architecture.Progress) string {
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

// chooseMemory carries out the click on a memory that waits.
func (r *root) chooseMemory(id, choice string) error {
	err := r.memory.Choose(id, choice)
	if err == nil {
		r.note("memory", map[string]string{"keep": "A memory was kept.", "drop": "A memory was dropped."}[choice])
	}
	return err
}

func (r *root) forgetMemory(id string) error {
	err := r.memory.Delete(id)
	if err == nil {
		r.note("memory", "A memory was forgotten.")
	}
	return err
}
