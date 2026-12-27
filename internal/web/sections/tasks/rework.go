package tasks

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// standard is what works when the user chose nothing.
func (p *Page) standard(what string) With {
	if p.needs.DefaultFor != nil {
		return p.needs.DefaultFor(what)
	}
	return With{}
}

// whatIs is the kind of work that a press begins.
var whatIs = map[string]string{"plan": "plan", "change": "plan", "design": "design", "build": "build", "again": "build", "review": "review", "reviewown": "review", "reviewplan": "review"}

// unchosen is who works when nobody was named: the engine set for it, or else the
// one of the open conversation.
func (p *Page) unchosen(what string) With {
	if with := p.standard(what); with.Engine != "" {
		return with
	}
	return p.leads()
}

// Order gives one piece of work that is not in the plan to a new worker. No engine
// is the usual one.
func (p *Page) Order(title, do string, with With) any {
	if with.Engine == "" {
		with = p.unchosen("build")
	}
	with.Mode = cmp.Or(with.Mode, p.modes()[with.Engine].Set)
	switch {
	case p.needs.Build == nil:
		return refused(errors.New("This is not offered here."))
	case p.ctx.Err() != nil:
		return refused(errors.New("Marshal is closing."))
	case with.Engine == "":
		return refused(errors.New("No engine is known yet. Wait a moment, then press again."))
	}
	p.mu.Lock()
	at := slices.IndexFunc(p.functions, func(f Function) bool { return f.ID == "build" && !f.Ready })
	why := ""
	if at >= 0 {
		why = p.functions[at].Why
	}
	p.mu.Unlock()
	if at >= 0 {
		return refused(errors.New(strings.TrimSpace("Nothing can be built yet. " + why)))
	}
	task := Task{Title: title, Do: do}
	p.start(&job{kind: "build", title: name(task), with: with},
		func(ctx context.Context) <-chan Event { return p.needs.Build(ctx, task, with) })
	return done()
}

func (p *Page) arrange(q request) any {
	if p.underway("build", q.ID) {
		return refused(errors.New("A worker is building this task. Stop it first."))
	}
	if slices.Contains(q.After, q.ID) {
		return refused(errors.New("A task cannot wait for itself."))
	}
	err := p.needs.Arrange(q.ID, q.After, q.Files)
	p.Again()
	return outcome(err)
}

func (p *Page) run(id string) (Run, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	at := slices.IndexFunc(p.runs, func(r Run) bool { return r.ID == id })
	if at < 0 {
		return Run{}, false
	}
	return p.runs[at], true
}

// afterReset is how long after its end a limit is taken as over: the clock of the
// engine can be a little behind.
const afterReset = 5 * time.Second

// goOnAfter lets the engine of a run go on when its limit is over.
func (p *Page) goOnAfter(q request) any {
	run, there := p.run(q.ID)
	if !there {
		return refused(errors.New("This work is not kept any more."))
	}
	if run.Limit == nil || run.Limit.Until.IsZero() {
		return refused(errors.New("It is not known when this limit is over."))
	}
	at := run.Limit.Until.Add(afterReset)
	return p.anew(request{ID: q.ID}, func(ctx context.Context, note string, with With) <-chan Event {
		return p.needs.GoOnAfter(ctx, run.ID, note, with, at)
	})
}

// goOn sends the work of a run back to a worker.
func (p *Page) goOn(q request) any {
	return p.anew(q, func(ctx context.Context, note string, with With) <-chan Event {
		return p.needs.GoOn(ctx, q.ID, note, with)
	})
}

// reopen says something to an ended worker, in its own session.
func (p *Page) reopen(q request) any {
	if strings.TrimSpace(q.Text) == "" {
		return refused(errors.New("Write first what the worker should know."))
	}
	return p.anew(request{ID: q.ID, Text: q.Text}, func(ctx context.Context, note string, _ With) <-chan Event {
		return p.needs.Reopen(ctx, q.ID, note)
	})
}

// anew gives the work of a run to a worker once more. When no engine was chosen it
// is the one that worked on it before.
func (p *Page) anew(q request, begin func(ctx context.Context, note string, with With) <-chan Event) any {
	run, there := p.run(q.ID)
	// The worker can finish before the next reading of the task list.
	if !there && p.needs.Runs != nil {
		runs, err := p.needs.Runs()
		if err != nil {
			return refused(err)
		}
		for _, current := range runs {
			if current.ID == q.ID {
				run, there = current, true
				break
			}
		}
	}
	if !there {
		return refused(errors.New("This work is not kept any more."))
	}
	if p.underway("build", q.ID) {
		return refused(errors.New("A worker is building this already."))
	}
	p.mu.Lock()
	busy, refusal := p.busy[q.ID], p.refused[q.ID].words()
	p.mu.Unlock()
	if busy {
		return refused(errors.New("This work is being taken in now."))
	}
	with := q.with()
	if with.Account != "" && !slices.ContainsFunc(run.Accounts, func(a Account) bool { return a.ID == with.Account }) {
		return refused(errors.New("This account cannot go on with it now. Choose another one."))
	}
	shown := with
	if with.Engine == "" || with.Account != "" {
		with, shown = With{Account: with.Account}, With{Engine: run.Engine, Model: run.Model, Effort: run.Effort}
	}
	of, mode := p.modes()[shown.Engine], run.Mode.Name
	if with.Mode != "" || shown.Engine != run.Engine {
		mode = of.name(cmp.Or(with.Mode, of.Now))
	}
	var note []string
	if q.TreeRepair {
		if run.Tree == nil || !run.Tree.Refused {
			return refused(errors.New("The tree check has changed. Look at Tasks again."))
		}
		lines := []string{run.Tree.First}
		for _, f := range run.Tree.Findings {
			if f.Text != "" && !f.Existing && !f.Unknown && f.Text != run.Tree.First {
				lines = append(lines, f.Text)
			}
		}
		note = append(note, strings.TrimSpace(strings.Join(lines, "\n")))
	}
	if words := strings.TrimSpace(q.Text); words != "" {
		note = append(note, words)
	}
	if q.Findings && run.Review != nil && len(run.Review.Findings) > 0 {
		lines := []string{"A reviewer found:"}
		for _, f := range run.Review.Findings {
			line := "- " + f.Wrong
			if f.Place != "" {
				line = "- " + f.Place + ": " + f.Wrong
			}
			lines = append(lines, line)
		}
		note = append(note, strings.Join(lines, "\n"))
	}
	if q.Repair && refusal == "" && len(run.Conflict) > 0 {
		refusal = "there are other changes at the same places in " + strings.Join(run.Conflict, ", ") + "."
	}
	if q.Repair && refusal != "" && len(run.Conflict) == 0 && !strings.Contains(refusal, "conflict marks") {
		if !strings.Contains(refusal, "No worker") {
			refusal = "No worker can settle this: " + refusal + " Settle it, then accept the work again."
		}
		return refused(errors.New(refusal))
	}
	if q.Repair && refusal != "" {
		into := run.Into
		if into == "" {
			into = "the user's branch"
		}
		note = append(note, "This work could not be merged into "+into+": "+refusal+"\nRepair that on your own branch, so that it can be merged.")
	}
	p.start(&job{kind: "build", title: name(run.Task), task: run.Task.ID, from: run.ID, with: shown, mode: mode},
		func(ctx context.Context) <-chan Event {
			return begin(ctx, strings.Join(note, "\n\n"), with)
		})
	p.mu.Lock()
	delete(p.refused, q.ID)
	p.mu.Unlock()
	return done()
}

func (p *Page) tell(id, text string) any {
	if text = strings.TrimSpace(text); text == "" {
		return refused(errors.New("Write first what the worker should know."))
	}
	p.mu.Lock()
	j := p.find(id)
	real := ""
	if j != nil {
		real = j.real
	}
	p.mu.Unlock()
	if j == nil {
		return refused(errors.New("It has already ended."))
	}
	if real == "" {
		return refused(errors.New("The worker has not started yet. Try again in a moment."))
	}
	return outcome(p.needs.TellJob(real, text))
}

// stopAll stops everything that runs here now.
func (p *Page) stopAll() any {
	p.mu.Lock()
	var ids []string
	for _, j := range p.jobs {
		if j.state == "running" {
			ids = append(ids, j.id)
		}
	}
	p.mu.Unlock()
	for _, id := range ids {
		p.stop(id)
	}
	others := 0
	if p.needs.StopAll != nil {
		others = p.needs.StopAll() // also what this page does not follow
	}
	if len(ids) == 0 && others == 0 {
		return refused(errors.New("Nothing runs any more."))
	}
	return done()
}
