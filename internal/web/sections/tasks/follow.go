package tasks

import (
	"context"
	"slices"
	"strconv"
	"time"
)

// every is how often the page asks what runs.
const every = 2 * time.Second

// look asks now and then what nobody tells: work that was ordered in the chat, its
// questions, a run that waited and works now, and which conversation is open.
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
		if p.old() {
			p.Again()
		}
	}
}

// old reports whether what was read last is no longer so.
func (p *Page) old() bool {
	p.mu.Lock()
	waits := map[string]string{}
	for _, r := range p.runs {
		if r.State == RunRunning && r.Waits != "" {
			waits[r.ID] = r.Waits
		}
	}
	shown := p.shown
	p.mu.Unlock()
	if p.needs.OwnIn != nil && p.talk() != shown {
		return true
	}
	if len(waits) == 0 {
		return false
	}
	runs, err := p.needs.Runs()
	return err == nil && slices.ContainsFunc(runs, func(r Run) bool { was, waited := waits[r.ID]; return waited && r.Waits != was })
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
		if now.Chat {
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
