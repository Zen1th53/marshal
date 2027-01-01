package marshal

import (
	"cmp"
	"context"
	"errors"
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

// noted begins something, unless Marshal is being removed, and notes that it starts and how it
// ended: what end says of its last event, "" for every other. named is what with the name of the
// task, and refused the last event of what did not begin.
func noted[E any](r *root, kind, what, named string, begin func() <-chan E, end func(E) string, refused func(why string) E) <-chan E {
	if err := r.gate.enter(); err != nil {
		out := make(chan E, 1)
		out <- refused(err.Error())
		close(out)
		return out
	}
	in := begin()
	r.noteHere(kind, what+" started.", named+" started.")
	out := make(chan E)
	go func() {
		defer close(out)
		defer r.gate.leave()
		for e := range in {
			if how := end(e); how != "" {
				r.noteHere(kind, what+" "+how, named+" "+how)
			}
			out <- e
		}
	}()
	return out
}

// job is noted for the work branch.
func (r *root) job(kind, what, named string, begin func() <-chan work.Event) <-chan work.Event {
	return noted(r, kind, what, named, begin, endOfWork, func(why string) work.Event { return work.Event{Kind: work.Failed, Text: why} })
}

// isLeft says that a job ended because the user chose Not now before anything of it had begun.
func isLeft(e work.Event) bool { return e.Kind == work.Failed && e.Text == leftForLater{}.Error() }

func endOfWork(e work.Event) string {
	switch {
	case isLeft(e):
		return "was left for later."
	case placeEnded(e):
		return "did not begin. " + e.Text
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
	return r.job("plan", "Plan", "Plan", func() <-chan work.Event {
		return r.asking(ctx, func(ctx context.Context) <-chan work.Event { return r.work.Plan(ctx, o) })
	})
}

func (r *root) build(ctx context.Context, o work.BuildOrder) <-chan work.Event {
	ctx = context.WithValue(ctx, newOrderKey{}, true)
	return r.job("build", "Build", "Build"+named(work.TitleOf(o.Task)), func() <-chan work.Event {
		return r.asking(ctx, func(ctx context.Context) <-chan work.Event {
			if strings.HasPrefix(o.Task.ID, placePrefix) {
				task, err := r.takeOrder(o.Task.ID)
				if err != nil {
					out := make(chan work.Event, 1)
					out <- work.Event{Kind: work.Failed, Text: err.Error()}
					close(out)
					return out
				}
				o.Task = task
			}
			return relay(r.work.Build(ctx, o), func(e work.Event) work.Event { return r.keepOrder(o.Task, e) })
		})
	})
}

func (r *root) review(ctx context.Context, o work.ReviewOrder) <-chan work.Event {
	return r.job("review", "Review", "Review"+named(r.titleOf(o.Run)), func() <-chan work.Event {
		return r.work.Review(ctx, o)
	})
}

// rework lets a worker go on from what a run has.
func (r *root) rework(ctx context.Context, o work.ReworkOrder) <-chan work.Event {
	r.placeSettled(o.Run) // the next worker gets a place of now
	r.sayOfRun(o.Run, "")
	return r.job("build", "Build", "Build"+named(r.titleOf(o.Run)), func() <-chan work.Event {
		return r.asking(ctx, func(ctx context.Context) <-chan work.Event { return r.work.Rework(ctx, o) })
	})
}

// reopen goes on in the own session of an ended worker, which then waits for the user's
// words after each answer.
func (r *root) reopen(ctx context.Context, run, words string) <-chan work.Event {
	return r.rework(ctx, work.ReworkOrder{Run: run, Same: true, Talk: true, Note: words})
}

func (r *root) replan(ctx context.Context, o work.PlanOrder) <-chan work.Event {
	return r.job("plan", "Plan", "Plan", func() <-chan work.Event {
		return r.asking(ctx, func(ctx context.Context) <-chan work.Event { return r.work.Replan(ctx, o) })
	})
}

func (r *root) design(ctx context.Context, o work.PlanOrder) <-chan work.Event {
	return r.job("plan", "Design", "Design", func() <-chan work.Event {
		return r.work.Design(ctx, o)
	})
}

func (r *root) reviewPlan(ctx context.Context, c work.EngineChoice, mode work.Mode) <-chan work.Event {
	return r.job("review", "Review of the plan", "Review of the plan", func() <-chan work.Event {
		return r.work.ReviewPlan(ctx, c, mode)
	})
}

// noteOrdered notes what the chat ordered. What a click began is noted where the click
// comes in.
func (r *root) noteOrdered(h work.Happening) {
	if !h.Chat {
		return
	}
	kind, what := h.What, map[string]string{"plan": "Plan", "design": "Design", "build": "Build", "review": "Review", "check": "Test run", "join": "Connection",
		"merge": "Accept", "decline": "Decline"}[h.What]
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
	} else if kind == "merge" && strings.HasPrefix(how, "has to wait") {
		short = "has to wait."
	}
	r.noteHere(kind, what+" "+short, what+named(h.Title)+" "+how)
}

// check runs the tests of the project. That they finished does not say that they passed.
func (r *root) check(ctx context.Context, run string) <-chan work.Event {
	return r.job("check", "Test run", "Test run"+named(r.titleOf(run)), func() <-chan work.Event {
		return r.work.Check(ctx, work.CheckOrder{Run: run})
	})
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
	click  map[string]int // runs that a click delivers now; it tells how that ended
}

func (d *deliveries) clicked(run string, by int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.click == nil {
		d.click = map[string]int{}
	}
	d.click[run] += by
}

func (d *deliveries) isClicked(run string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.click[run] > 0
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

// decide carries out a click on a result. shown is the version that the window showed; the work
// branch refuses the click when the run is another one by now.
func (r *root) decide(ctx context.Context, run, shown string, accept bool, own work.OwnWay, files []string) (d work.Delivery, said string, merged bool, err error) {
	if accept {
		shown = r.places.of(shown)
	}
	merged = r.savedRun(run).State == work.RunAccepted
	r.merges.clicked(run, 1)
	defer r.merges.clicked(run, -1)
	// The compiler before a merge can take minutes, and closing Marshal does not wait for it. A merge
	// that began comes to its end all the same.
	ctx, end := context.WithCancel(ctx)
	defer end()
	defer context.AfterFunc(r.life, end)()
	d, said, err = r.work.Decide(ofRun(ctx, run), run, shown, accept, own, files)
	if err == nil || d.Into != "" {
		r.placeSettled(run)
		r.sayOfRun(run, "")
	}
	return d, said, merged, err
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
	if err := r.gate.enter(); err != nil {
		return out, err
	}
	defer r.gate.leave()
	if err := r.merges.begin(); err != nil {
		return out, err
	}
	defer r.merges.run.Done()
	return do()
}

// accept merges a run. The conversation from which the click came keeps a line about it.
func (r *root) accept(ctx context.Context, run, shown, conversation string) (work.Delivery, error) {
	return delivers(r, func() (work.Delivery, error) {
		d, _, merged, err := r.decide(ctx, run, shown, true, "", nil)
		if line := r.noteMerge(run, conversation, merged, d, err); line != "" {
			r.before.tell(line) // the other window has heard nothing
		}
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
		if line := r.noteMerge(run, conversation, merged, d, err); line != "" {
			r.before.tell(line)
		}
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
// before the click. The conversation that ordered the work is told; the one of the click only when
// that one is gone or the work has none. untold is the line when no conversation has it.
func (r *root) noteMerge(run, conversation string, merged bool, d work.Delivery, err error) (untold string) {
	if d.Into != "" { // also with an error: then only the list of runs is behind
		if !r.merges.tells(run, merged) {
			return ""
		}
		here := "The work" + named(r.titleOf(run)) + " was accepted into " + d.Into + "."
		r.noteHere("merge", "The work of a build was accepted.", here)
		if at := r.savedRun(run).Conversation; at != "" {
			if _, err := r.conversation.Open(at); err == nil {
				conversation = at
			}
		}
		if conversation == "" || isEarlier(conversation) {
			untold = here
		} else if err := r.conversation.Remark(conversation, here); err != nil { // the merge is there all the same
			r.note("conversation", "The line about a merge could not be saved in its conversation.")
		}
	} else if errors.Is(err, work.ErrConnectingAgain) || errors.Is(err, work.ErrNotYet) { // the normal course: made again after another Accept, or the user has to choose first
		r.noteHere("merge", "Accept has to wait.", "Accept"+named(r.titleOf(run))+" has to wait: "+err.Error())
	} else if err != nil {
		r.noteHere("merge", "Accept failed.", "Accept"+named(r.titleOf(run))+" failed: "+err.Error()) // it names files
	}
	return untold
}

// mergedAlone tells of a merge that no click made: one that a tool of an engine ordered, or that
// followed a review. conversation is that of the tool, or empty. The work branch still holds the
// project, so nothing waits here.
func (r *root) mergedAlone(run, conversation string) {
	if r.merges.isClicked(run) {
		return
	}
	r.beside.Go(func() {
		r.sayOfRun(run, "")
		k := r.savedRun(run)
		if line := r.noteMerge(run, conversation, false, work.Delivery{Branch: k.Branch, Into: k.Into}, nil); line != "" {
			r.before.tell(line)
		}
	})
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
	return r.notedMap(ctx, "Map drawing", func() <-chan architecture.Event { return r.mapped.CreateWith(ctx, wish, r.workerNamed(who)) })
}

func (r *root) readPart(ctx context.Context, part string, who architecture.Worker) <-chan architecture.Event {
	return r.notedMap(ctx, "Reading of a part", func() <-chan architecture.Event { return r.mapped.ReadPartWith(ctx, part, r.workerNamed(who)) })
}

func (r *root) notedMap(ctx context.Context, what string, begin func() <-chan architecture.Event) <-chan architecture.Event {
	return noted(r, "map", what, what, begin, func(e architecture.Event) string {
		return endOfMap(ctx, e.Kind == architecture.KindFinished, e.Kind == architecture.KindFailed, e.Text)
	}, func(why string) architecture.Event {
		return architecture.Event{Kind: architecture.KindFailed, Text: why}
	})
}

func (r *root) index(ctx context.Context) <-chan architecture.Progress {
	return noted(r, "map", "Index", "Index", func() <-chan architecture.Progress { return r.mapped.Index(ctx) }, func(p architecture.Progress) string {
		return endOfMap(ctx, p.Finished, p.Failed, p.Text)
	}, func(why string) architecture.Progress { return architecture.Progress{Failed: true, Text: why} })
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
	err := r.noteMemory(id, map[string]string{"keep": "kept", "drop": dropped}[choice], do)
	if err == nil { // the notice tells how many wait
		r.before.say(notice{id: earlierMemories})
	}
	return r.thenWithheld(err)
}

const dropped = "dropped"

// noteMemory does something with a memory. Only one that was dropped is named: the journal
// only grows, and one that is kept can be forgotten later, its title too. The title is
// looked up before, because it can be gone afterwards.
func (r *root) noteMemory(id, how string, do func() error) error {
	title := ""
	if how == dropped {
		title = r.titleOfMemory(id)
	}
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
	return ""
}
