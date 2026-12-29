package tasks

import (
	"errors"
	"slices"
	"time"
)

// still is since when the worker of a job stands still, although nobody holds it and it asks
// nothing. It is zero for one that works, and once its work was sent again. It needs mu.
func (p *Page) still(j *job) time.Time {
	if j.state != "running" || j.kind != "build" || j.question != nil || p.waits(j) != "" {
		return time.Time{}
	}
	at := slices.IndexFunc(p.runs, func(r Run) bool { return r.ID == j.run && r.State == RunRunning })
	if at < 0 || p.runs[at].Paused || p.runs[at].Waits != "" || p.resent[j.run].Equal(p.runs[at].Still) {
		return time.Time{}
	}
	return p.runs[at].Still
}

// sendAgain ends the answer of a worker that stands still, and lets it go on.
func (p *Page) sendAgain(run string) any {
	p.mu.Lock()
	at := slices.IndexFunc(p.jobs, func(j *job) bool { return j.run == run && j.kind == "build" && j.state == "running" })
	if at < 0 {
		p.mu.Unlock()
		return refused(errors.New("It has already ended."))
	}
	j := p.jobs[at]
	since := p.still(j)
	if since.IsZero() {
		_, sent := p.resent[run]
		p.mu.Unlock()
		if sent {
			return refused(errors.New("Its work has been sent again already."))
		}
		return refused(errors.New("The worker is at work again, so nothing was sent."))
	}
	p.resent[run] = since // from here on a second press finds it done
	p.mu.Unlock()
	err := p.needs.SendAgain(run)
	p.mu.Lock()
	if err != nil {
		delete(p.resent, run)
	} else {
		j.writing, j.thinking, j.progress = false, false, ""
	}
	p.mu.Unlock()
	p.changed()
	p.Again()
	return outcome(err)
}
