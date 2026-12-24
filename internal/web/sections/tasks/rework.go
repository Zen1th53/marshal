package tasks

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// standard is what works when the user chose nothing.
func (p *Page) standard() With {
	if p.needs.Default == nil {
		return With{}
	}
	return p.needs.Default()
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

// goOn sends the work of a run back to a worker. When no engine was chosen it is
// the one that worked on it before.
func (p *Page) goOn(q request) any {
	run, there := p.run(q.ID)
	if !there {
		return refused(errors.New("This work is not kept any more."))
	}
	if p.underway("build", q.ID) {
		return refused(errors.New("A worker is building this already."))
	}
	p.mu.Lock()
	busy, refusal := p.busy[q.ID], p.refused[q.ID]
	p.mu.Unlock()
	if busy {
		return refused(errors.New("This work is being taken in now."))
	}
	with := With{q.Engine, q.Model, q.Effort}
	if with.Engine == "" {
		with = With{Engine: run.Engine, Model: run.Model, Effort: run.Effort}
	}
	var note []string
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
	if q.Repair && refusal != "" {
		into := run.Into
		if into == "" {
			into = "the user's branch"
		}
		note = append(note, "This work could not be merged into "+into+": "+refusal+"\nRepair that on your own branch, so that it can be merged.")
	}
	p.start(&job{kind: "build", title: name(run.Task), task: run.Task.ID, run: run.ID, with: with},
		func(ctx context.Context) <-chan Event {
			return p.needs.GoOn(ctx, run.ID, strings.Join(note, "\n\n"), with)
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
	if len(ids) == 0 {
		return refused(errors.New("Nothing runs any more."))
	}
	for _, id := range ids {
		p.stop(id)
	}
	return done()
}
