package report

import (
	"errors"
	"time"
)

// movedFrom is the folder that Needs.Moved asks about.
type movedFrom struct {
	Folder string `json:"folder"`
}

// watchMoved asks whether the project was in another folder before, beside the page. An open
// question is asked again, because another window can settle it.
func (p *Page) watchMoved() {
	defer p.running.Done()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for p.askMoved() {
		select {
		case <-p.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// askMoved reads the question, and reports whether it is open.
func (p *Page) askMoved() bool {
	p.asksMoved.Lock()
	defer p.asksMoved.Unlock()
	folder, ask := p.needs.Moved()
	p.mu.Lock()
	was := p.moved
	p.moved = nil
	if ask {
		p.moved = &movedFrom{Folder: folder}
	}
	fresh := (was == nil) != (p.moved == nil) || was != nil && *was != *p.moved
	p.mu.Unlock()
	if fresh {
		p.changed()
	}
	return ask
}

// answerMoved passes on the answer for the folder that the user has read.
func (p *Page) answerMoved(folder, choice string) any {
	yes := choice == "yes"
	if !yes && choice != "no" {
		return refused(errors.New("The request could not be read."))
	}
	if yes && p.busy() {
		return refused(errors.New("Something still runs here. Wait for its end or stop it, then answer."))
	}
	p.asksMoved.Lock()
	defer p.asksMoved.Unlock()
	p.mu.Lock()
	open := p.moved != nil && p.moved.Folder == folder
	p.mu.Unlock()
	if !open {
		return refused(errors.New("This question is already settled."))
	}
	if err := p.needs.AnswerMoved(yes); err != nil {
		return refused(err)
	}
	p.mu.Lock()
	p.moved = nil
	if yes {
		p.then = "Marshal starts anew with the conversations and memories that this project had before."
	}
	p.mu.Unlock()
	p.changed()
	return map[string]any{"status": "done"}
}
