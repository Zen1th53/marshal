package marshal

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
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
	o.Reference = cmp.Or(o.Reference, r.placeIn(o.Text))
	return noted(r, "plan", "Plan", "Plan", r.asking(ctx, func(ctx context.Context) <-chan work.Event { return r.work.Plan(ctx, o) }), endOfWork)
}

func (r *root) build(ctx context.Context, o work.BuildOrder) <-chan work.Event {
	return noted(r, "build", "Build", "Build"+named(work.TitleOf(o.Task)), r.asking(ctx, func(ctx context.Context) <-chan work.Event { return r.work.Build(ctx, o) }), endOfWork)
}

func (r *root) review(ctx context.Context, o work.ReviewOrder) <-chan work.Event {
	return noted(r, "review", "Review", "Review"+named(r.titleOf(o.Run)), r.work.Review(ctx, o), endOfWork)
}

// rework lets a worker go on from what a run has.
func (r *root) rework(ctx context.Context, o work.ReworkOrder) <-chan work.Event {
	return noted(r, "build", "Build", "Build"+named(r.titleOf(o.Run)), r.asking(ctx, func(ctx context.Context) <-chan work.Event { return r.work.Rework(ctx, o) }), endOfWork)
}

// reopen goes on in the own session of an ended worker, which then waits for the user's
// words after each answer.
func (r *root) reopen(ctx context.Context, run, words string) <-chan work.Event {
	return r.rework(ctx, work.ReworkOrder{Run: run, Same: true, Talk: true, Note: words})
}

func (r *root) replan(ctx context.Context, o work.PlanOrder) <-chan work.Event {
	return noted(r, "plan", "Plan", "Plan", r.asking(ctx, func(ctx context.Context) <-chan work.Event { return r.work.Replan(ctx, o) }), endOfWork)
}

func (r *root) design(ctx context.Context, o work.PlanOrder) <-chan work.Event {
	return noted(r, "plan", "Design", "Design", r.work.Design(ctx, o), endOfWork)
}

func (r *root) reviewPlan(ctx context.Context, c work.EngineChoice, mode work.Mode) <-chan work.Event {
	return noted(r, "review", "Review of the plan", "Review of the plan", r.work.ReviewPlan(ctx, c, mode), endOfWork)
}

// noteOrdered notes what the chat ordered. What a click began is noted where the click
// comes in.
func (r *root) noteOrdered(h work.Happening) {
	if !h.Chat {
		return
	}
	kind, what := h.What, map[string]string{"plan": "Plan", "design": "Design", "build": "Build", "review": "Review", "check": "Test run", "join": "Connection",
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
	all, _ := r.work.SavedRuns()
	return runIn(all, run).Task.Title
}

// runNamed is the run with that ID, an empty one when it is not there.
func (r *root) runNamed(id string) work.Run {
	all, _ := r.work.Runs()
	return runIn(all, id)
}

func runIn(all []work.Run, id string) work.Run {
	for _, k := range all {
		if k.ID == id {
			return k
		}
	}
	return work.Run{}
}

// deliveries are the merges and the like that run. They are no jobs of the work branch, so
// the end of Marshal waits for them here.
type deliveries struct {
	mu     sync.Mutex
	closed bool
	run    sync.WaitGroup
	unsaid map[string]bool // merged runs, by their IDs: no window has been told yet
	said   map[string]bool
}

// tells says once for each run that its merge is to be told. merged is how it was before the
// click: what an earlier click merged was told then.
func (d *deliveries) tells(run string, merged bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.said[run] || merged && !d.unsaid[run] {
		return false
	}
	if d.said == nil {
		d.said = map[string]bool{}
	}
	d.said[run] = true
	return true
}

func (d *deliveries) later(run string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.unsaid == nil {
		d.unsaid = map[string]bool{}
	}
	d.unsaid[run] = true
}

// versions are the versions of runs as the windows know them. A window sends the one that it
// showed back with a click, and the work branch refuses the click when the run is another one
// by now. A refused merge, and a place that the user has chosen again, make another version too,
// though the work is the same: they must not make the next click too old, however late a window
// reads the runs again.
type versions struct {
	mu    sync.Mutex
	shown map[string]string // what the windows are given for a version that was made so
}

func (v *versions) of(decision string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return cmp.Or(v.shown[decision], decision)
}

// keep lets the version of before go on to count, when the work is still the same.
func (v *versions) keep(before, now work.Run) {
	if before.Decision == now.Decision || !sameWork(before, now) {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.shown == nil {
		v.shown = map[string]string{}
	}
	v.shown[now.Decision] = cmp.Or(v.shown[before.Decision], before.Decision)
}

// runsShown are the runs for a window.
func (r *root) runsShown() ([]work.Run, error) {
	all, err := r.work.Runs()
	for i := range all {
		all[i].Decision = r.versions.of(all[i].Decision)
	}
	return all, err
}

// sameWork says that nothing about a run changed for which a user would look again before a
// click on its result.
func sameWork(a, b work.Run) bool {
	return a.State == b.State && a.Commit == b.Commit && a.Branch == b.Branch && a.Newer == b.Newer && a.Next == b.Next &&
		a.Reviewing == b.Reviewing && a.CanUndoJoin == b.CanUndoJoin && reflect.DeepEqual(a.Review, b.Review) &&
		reflect.DeepEqual(a.Check, b.Check) && reflect.DeepEqual(a.Connection, b.Connection)
}

// decide carries out a click on a result. shown is the version that the window showed.
func (r *root) decide(ctx context.Context, run, shown string, accept bool, own work.OwnWay, files []string) (d work.Delivery, said string, merged bool, err error) {
	before := r.savedRun(run)
	if shown != "" && shown == r.versions.of(before.Decision) {
		shown = before.Decision
	}
	d, said, err = r.work.Decide(ofRun(ctx, run), run, shown, accept, own, files)
	if accept && err != nil && shown == before.Decision {
		r.versions.keep(before, r.savedRun(run))
	}
	return d, said, before.State == work.RunAccepted, err
}

func (r *root) savedRun(id string) work.Run {
	all, _ := r.work.SavedRuns()
	return runIn(all, id)
}

func (d *deliveries) begin() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errors.New("Marshal is being closed, so nothing was done.")
	}
	d.run.Add(1)
	return nil
}

// close lets none begin any more and waits for the others.
func (d *deliveries) close() {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	d.run.Wait()
}

// delivers carries out a click on the work of a run. Until it is done, Marshal is at work.
func delivers[A any](r *root, do func() (A, error)) (out A, err error) {
	if err := r.merges.begin(); err != nil {
		return out, err
	}
	defer r.merges.run.Done()
	r.underWay.Add(1)
	defer r.underWay.Add(-1)
	return do()
}

// accept merges a run. The conversation from which the click came keeps a line about it.
func (r *root) accept(ctx context.Context, run, shown, conversation string) (work.Delivery, error) {
	return delivers(r, func() (work.Delivery, error) {
		d, _, merged, err := r.decide(ctx, run, shown, true, "", nil)
		r.noteMerge(run, conversation, merged, d, err)
		return d, err
	})
}

// acceptPast merges a run after the user's own changes were taken out of its way. files are
// those that the window named beside the click; no others are touched.
func (r *root) acceptPast(ctx context.Context, run, shown, conversation string, files []string, aside bool) (work.Delivery, string, error) {
	said := ""
	d, err := delivers(r, func() (work.Delivery, error) {
		d, words, merged, err := r.pastOwn(ctx, run, shown, files, aside)
		said = words
		r.noteMerge(run, conversation, merged, d, err)
		return d, err
	})
	return d, said, err
}

// settle is acceptPast for the page, which accepts the run by itself afterwards and then
// tells how that ended. So this only says what the page does not hear there. After an error
// the page does not accept it. The work branch touches no other files than those it has named.
func (r *root) settle(ctx context.Context, run, shown string, files []string, aside bool) (string, error) {
	return delivers(r, func() (string, error) {
		d, said, merged, err := r.pastOwn(ctx, run, shown, files, aside)
		if d.Into != "" && !merged {
			r.merges.later(run)
		}
		if err == nil || d.Into != "" || len(r.runNamed(run).InTheWay) > 0 {
			return said, nil
		}
		if refusal := errors.Unwrap(err); refusal != nil { // what became of the changes stands before it
			said = strings.TrimSpace(strings.TrimSuffix(err.Error(), refusal.Error()))
			r.noteOwn(said)
			return said, nil
		}
		r.noteMerge(run, "", merged, d, err)
		return "", err
	})
}

func (r *root) pastOwn(ctx context.Context, run, shown string, files []string, aside bool) (d work.Delivery, said string, merged bool, err error) {
	own := work.OwnCommit
	if aside {
		own = work.OwnAside
	}
	d, said, merged, err = r.decide(ctx, run, shown, true, own, files)
	if said != "" {
		r.noteOwn(said)
	}
	return d, said, merged, err
}

func (r *root) noteOwn(said string) {
	r.noteHere("merge", "The user's own changes were taken out of the way of a merge.", said) // it names files
}

// noteMerge notes how a merge ended, once for each run. merged says that it was so already
// before the click.
func (r *root) noteMerge(run, conversation string, merged bool, d work.Delivery, err error) {
	if d.Into != "" { // also with an error: then only the list of runs is behind
		if !r.merges.tells(run, merged) {
			return
		}
		here := "The work" + named(r.titleOf(run)) + " was merged into " + d.Into + "."
		r.noteHere("merge", "The work of a build was merged.", here)
		if conversation != "" && !isEarlier(conversation) {
			if err := r.conversation.Remark(conversation, here); err != nil { // the merge is there all the same
				r.note("conversation", "The line about a merge could not be saved in its conversation.")
			}
		}
	} else if err != nil {
		r.noteHere("merge", "Merge failed.", "Merge"+named(r.titleOf(run))+" failed: "+err.Error()) // it names files
	}
}

func (r *root) decline(ctx context.Context, run, shown string) (work.Delivery, error) {
	return delivers(r, func() (work.Delivery, error) {
		d, _, _, err := r.decide(ctx, run, shown, false, "", nil)
		if d.Branch != "" { // as above
			r.noteHere("decline", "The work of a build was declined.", "The work"+named(r.titleOf(run))+" was declined.")
		} else if err != nil {
			r.noteHere("decline", "Declining failed.", "Declining"+named(r.titleOf(run))+" failed: "+err.Error())
		}
		return d, err
	})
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
	return r.decideMemory(id, choice, func() error { return r.memory.ChooseSeen(id, choice, seen) })
}

// chooseMemoryBeside is chooseMemory for the page, which also names the memory that stood
// beside the one that waits, and that a keep replaces.
func (r *root) chooseMemoryBeside(id, choice string, seen time.Time, target string, changed time.Time) error {
	if choice != "keep" {
		return r.chooseMemory(id, choice, seen)
	}
	return r.decideMemory(id, choice, func() error { return r.memory.KeepSeen(id, seen, target, changed) })
}

func (r *root) decideMemory(id, choice string, do func() error) error {
	err := r.noteMemory(id, map[string]string{"keep": "kept", "drop": "dropped"}[choice], do)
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
