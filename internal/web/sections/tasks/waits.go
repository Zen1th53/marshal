package tasks

import (
	"slices"
	"time"
)

// Item is a job or a run that the user should know of.
type Item struct {
	ID    string // the job, or the run when it has none here
	Run   string
	Kind  string // "plan", "build" or "review"
	Title string
	Text  string // its question
	State string // "done" or "failed", when it has ended
	At    time.Time
}

// Questions are the jobs that wait for an answer.
func (p *Page) Questions() []Item {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Item
	for _, j := range p.jobs {
		if j.state == "running" && j.question != nil {
			out = append(out, Item{ID: j.id, Run: j.run, Kind: j.kind, Title: j.title, Text: j.question.Text})
		}
	}
	return out
}

// Finished are the runs that wait for an Accept or a Decline.
func (p *Page) Finished() []Item {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Item
	for _, r := range p.runs {
		if p.waitsForWord(r) && (p.needs.Accept != nil || p.needs.Decline != nil) {
			out = append(out, Item{ID: r.ID, Run: r.ID, Kind: "build", Title: name(r.Task)})
		}
	}
	return out
}

// waitsForWord is the one rule by which everything counts the results that wait for
// the user: it is built, it changed something, and no other run took its place. One
// that was stopped, failed or was declined took no place. It needs mu.
func (p *Page) waitsForWord(r Run) bool {
	if r.State != RunFinished || r.Empty || p.goesOn(r) {
		return false
	}
	return r.Next == "" || slices.ContainsFunc(p.runs, func(next Run) bool {
		return next.ID == r.Next && (next.State == RunStopped || next.State == RunFailed || next.State == RunDeclined)
	})
}

// goesOn reports whether a worker is being sent on with a run just now. It needs mu.
func (p *Page) goesOn(r Run) bool {
	return slices.ContainsFunc(p.jobs, func(j *job) bool { return j.from == r.ID && j.state == "running" })
}

// held is the one rule for the work that a used-up limit stopped: the user has to say
// how it goes on, until somebody works on it again. It needs mu.
func (p *Page) held(r Run) bool {
	if r.AtLimit {
		return !p.goesOn(r)
	}
	if r.State != RunFailed || r.Limit == nil || r.Next != "" || p.needs.GoOn == nil && p.needs.GoOnAfter == nil || p.goesOn(r) {
		return false
	}
	return !slices.ContainsFunc(p.runs, func(later Run) bool {
		return later.Started.After(r.Started) && later.Task.ID == r.Task.ID && later.Task.Do == r.Task.Do && later.Task.Title == r.Task.Title
	})
}

// Held are the runs that a limit stopped and that wait for the user's choice.
func (p *Page) Held() []Item {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Item
	for _, r := range p.runs {
		if p.held(r) {
			out = append(out, Item{ID: r.ID, Run: r.ID, Kind: "build", Title: name(r.Task)})
		}
	}
	return out
}

// Ends are the runs and the other jobs that have come to an end by themselves.
func (p *Page) Ends() []Item {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Item
	for _, r := range p.runs {
		state := map[string]string{RunFinished: "done", RunAccepted: "done", RunDeclined: "done", RunFailed: "failed"}[r.State]
		if state != "" && !r.Ended.IsZero() {
			out = append(out, Item{ID: r.ID, Run: r.ID, Kind: "build", Title: name(r.Task), State: state, At: r.Ended})
		}
	}
	for _, j := range p.jobs {
		if j.kind != "build" && (j.state == "done" || j.state == "failed") {
			out = append(out, Item{ID: j.id, Run: j.run, Kind: j.kind, Title: j.title, State: j.state, At: j.ended})
		}
	}
	return out
}
