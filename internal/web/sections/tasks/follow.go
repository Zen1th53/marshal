package tasks

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"
)

// every is how often the page asks what runs.
const every = 2 * time.Second

// look asks now and then what nobody tells: work that was ordered in the chat, its
// questions, what another window accepted, declined, sent back or planned, a worker
// that ended, and which conversation is open.
func (p *Page) look() {
	defer p.running.Done()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-tick.C:
		}
		p.jobsNow()
		if p.moved() {
			p.changed()
		}
		if p.old() {
			p.Again()
		}
	}
}

// old reports whether what was read last is no longer so.
func (p *Page) old() bool {
	p.mu.Lock()
	shown, stood, loading, functions := p.shown, p.stand, p.loading, p.functions
	p.mu.Unlock()
	if loading {
		return false // it is being read just now
	}
	if p.needs.OwnIn != nil && p.talk() != shown {
		return true
	}
	// What stops a worker can be over without a word to this page, whether a click could end it or not.
	if slices.ContainsFunc(functions, func(f Function) bool { return !f.Ready && (f.ID == "build" || f.Prepare != nil) }) && !same(p.needs.Functions(p.ctx), functions) {
		return true
	}
	var now stand
	var err error
	if p.needs.Runs != nil {
		if now.runs, err = p.needs.Runs(); err != nil {
			return false // the list that is shown stays
		}
	}
	if p.needs.Tasks != nil {
		if now.tasks, err = p.needs.Tasks(); err != nil {
			return false
		}
	}
	if p.needs.Goal != nil {
		if now.goal, err = p.needs.Goal(); err != nil {
			return false
		}
	}
	return now.words() != stood
}

func same(a, b []Function) bool {
	one, _ := json.Marshal(a)
	two, _ := json.Marshal(b)
	return string(one) == string(two)
}

// lookAtOwn reads only what was changed outside a run, for a page that is in view: the
// user changes files without a word, and in a large project it takes too long to ask all
// the time. One look runs at a time. After an error the list that is shown stays.
func (p *Page) lookAtOwn() {
	talk := p.talk()
	p.mu.Lock()
	if p.needs.OwnIn == nil || p.looking || p.loading || !p.loaded || p.shown != talk {
		p.mu.Unlock()
		return
	}
	p.looking = true
	version := p.version
	p.mu.Unlock()
	own, err := p.needs.OwnIn(p.ctx, talk)
	p.mu.Lock()
	p.looking = false
	// What was read as a whole meanwhile is newer.
	fresh := err == nil && !p.loading && p.version == version && !slices.Equal(own, p.own)
	if fresh {
		p.own = own
	}
	p.mu.Unlock()
	if fresh {
		p.changed()
	}
}

// stand is what is compared to see whether another window has changed something.
type stand struct {
	runs  []Run
	tasks []Task
	goal  Goal
}

// words leaves out the figures that a worker changes while it works.
func (s stand) words() string {
	runs := []string{}
	for _, r := range s.runs {
		if r.State == RunRunning {
			r = Run{ID: r.ID, State: r.State, Tree: r.Tree, Waits: r.Waits, Next: r.Next, Paused: r.Paused, Reviewing: r.Reviewing, Still: r.Still}
		}
		r.Report = ""
		// Decision and connection fields are private to the buttons, but can change alone.
		one, _ := json.Marshal([]any{r, r.Decision, r.JoinID, r.Joining, r.CanUndoJoin, r.Still})
		runs = append(runs, string(one))
	}
	slices.Sort(runs)
	all, _ := json.Marshal([]any{runs, s.tasks, s.goal})
	return string(all)
}

// jobsNow follows what was ordered in the chat, and puts the questions of all jobs
// as they are now.
func (p *Page) jobsNow() {
	if p.needs.Jobs == nil || p.ctx.Err() != nil {
		return
	}
	asked := time.Now()
	jobs := p.needs.Jobs()
	fresh := false
	p.mu.Lock()
	for _, now := range jobs {
		at := slices.IndexFunc(p.jobs, func(j *job) bool { return j.real == now.ID && j.state == "running" })
		if at < 0 {
			continue
		}
		j := p.jobs[at]
		switch {
		case now.Question != nil && now.Question.Withdrawn:
			if j.question != nil && j.question.ID == now.Question.ID {
				j.question, j.settled, fresh = nil, now.Question.ID, true
			}
		case now.Question == nil && j.question != nil && j.askedAt.Before(asked):
			j.question, fresh = nil, true // it was answered in another window
		case now.Question != nil && j.question == nil && now.Question.ID != j.settled:
			p.next++
			j.ask(*now.Question, "ask-"+strconv.Itoa(p.next))
			fresh = true
		}
	}
	p.mu.Unlock()
	for _, now := range jobs {
		// Marshal connects a branch again by itself when an Accept found that it no longer fits.
		if now.Chat || now.What == "join" {
			one := &job{kind: now.What, title: now.Title, run: now.Run, started: now.Started, with: now.With}
			if one.kind == "build" {
				one.run = now.ID
			}
			p.follow(now.ID, one)
		}
	}
	if fresh {
		p.changed()
	}
}

// follow shows a job that this page has not started, once.
func (p *Page) follow(id string, j *job) {
	if p.needs.Watch == nil {
		return
	}
	p.mu.Lock()
	known := p.following[id] || slices.ContainsFunc(p.jobs, func(k *job) bool { return k.real == id })
	if !known {
		p.following[id] = true
	}
	p.mu.Unlock()
	if known {
		return
	}
	defer func() {
		p.mu.Lock()
		delete(p.following, id)
		p.mu.Unlock()
	}()
	ctx, cancel := context.WithCancel(p.ctx)
	events, runs := p.needs.Watch(ctx, id)
	if !runs {
		cancel()
		return
	}
	j.real, j.cancel = id, cancel
	p.start(j, func(context.Context) <-chan Event { return events })
}
