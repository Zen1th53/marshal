package tasks

import (
	"context"
	"errors"
	"strings"
)

// thePlan stands for the plan itself where a review names what it reads.
const thePlan = "+plan"

// beside carries out the presses that begin no job. known is false for the others.
func (p *Page) beside(action string, q request) (answer any, known bool) {
	n := p.needs
	then := func(err error) (any, bool) {
		p.Again()
		return outcome(err), true
	}
	task := Task{ID: q.ID, Title: strings.TrimSpace(q.Title), Do: strings.TrimSpace(q.Text), Done: strings.TrimSpace(q.Done)}
	switch {
	case action == "add" && n.AddTask != nil:
		if task.Title == "" && task.Do == "" {
			return refused(errors.New("Write first what should be done.")), true
		}
		return then(n.AddTask(task))
	case action == "words" && n.ChangeTask != nil:
		if p.underway("build", q.ID) {
			return refused(errors.New("A worker is building this task. Stop it first.")), true
		}
		return then(n.ChangeTask(task))
	case action == "talk" && n.Talk != nil:
		return then(n.Talk(q.ID, q.On))
	case action == "pause" && n.Pause != nil:
		return then(n.Pause(q.ID, q.On))
	case action == "pauseall" && n.PauseAll != nil:
		if n.PauseAll(q.On) == 0 {
			return then(errors.New("There is no worker left for this."))
		}
		return then(nil)
	case action == "notes" && n.SaveNotes != nil:
		return then(n.SaveNotes(q.Requirements, q.Design))
	case action == "forget" && n.ForgetGoal != nil:
		return then(n.ForgetGoal())
	case action == "leftovers" && n.RemoveLeftovers != nil:
		if len(q.IDs) == 0 {
			return refused(errors.New("Choose first what should go.")), true
		}
		gone, err := n.RemoveLeftovers(p.ctx, q.IDs, q.Branches, q.Lose)
		p.Again()
		if err != nil {
			return refused(err), true
		}
		gone.Kept = append([]string{}, gone.Kept...)
		return map[string]any{"status": "done", "removed": gone}, true
	case action == "bring" && n.Bring != nil:
		return then(n.Bring(p.ctx, q.ID))
	}
	return nil, false
}

// test runs the tests of the project on a run, or on the user's branch.
func (p *Page) test(id string) any {
	title, of := "The tests of your branch", id
	if id == "" {
		of = theBranch
	} else {
		run, there := p.run(id)
		if !there {
			return refused(errors.New("This work is not kept any more."))
		}
		title = name(run.Task)
	}
	if p.underway("check", of) {
		return refused(errors.New("These tests run already."))
	}
	p.start(&job{kind: "check", title: title, run: id, task: of},
		func(ctx context.Context) <-chan Event { return p.needs.Check(ctx, id) })
	return done()
}

// theBranch stands for the user's branch where a job names what it tests.
const theBranch = "+branch"

// more reads what is only shown for a press.
func (p *Page) more(what, run string) any {
	n := p.needs
	var err error
	out := map[string]any{"status": "done"}
	switch {
	case what == "steps" && n.Steps != nil:
		var events []Event
		events, err = n.Steps(run)
		out["steps"] = told(events)
	case what == "leftovers" && n.Leftovers != nil:
		var all []Leftover
		all, err = n.Leftovers(p.ctx)
		out["leftovers"] = append([]Leftover{}, all...)
	case what == "branches" && n.Branches != nil:
		var all []Branch
		all, err = n.Branches(p.ctx)
		held := ""
		if err == nil && n.BranchesHeld != nil {
			held, err = n.BranchesHeld(p.ctx)
		}
		out["branches"], out["held"] = append([]Branch{}, all...), held
	default:
		err = errors.New("This is not offered here.")
	}
	if err != nil {
		return refused(err)
	}
	return out
}

// told is what a worker did, step by step: its words, and each use of a tool once,
// as it ended.
func told(events []Event) []map[string]any {
	out, at := []map[string]any{}, map[string]int{}
	for _, e := range events {
		switch e.Kind {
		case TextPiece:
			if n := len(out); n > 0 && out[n-1]["text"] != nil {
				out[n-1]["text"] = out[n-1]["text"].(string) + e.Text
			} else if strings.TrimSpace(e.Text) != "" {
				out = append(out, map[string]any{"text": e.Text})
			}
		case ActivityStep:
			one := e.Activity.draw()
			if i, there := at[e.Activity.ID]; there && e.Activity.ID != "" {
				if one["title"] == "" {
					one["title"] = out[i]["title"]
				}
				if one["output"] == "" && out[i]["output"] != "" {
					one["output"], one["cut"] = out[i]["output"], one["cut"] == true || out[i]["cut"] == true
				}
				if one["change"] == "" {
					one["change"] = out[i]["change"]
				}
				out[i] = one
				continue
			}
			at[e.Activity.ID] = len(out)
			out = append(out, one)
		}
	}
	return out
}
