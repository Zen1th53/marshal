package tasks

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	textShown  = 4000 // characters of what an engine writes, the last ones
	stepsShown = 12

	outputShown = 4000
	changeShown = 4000
	jobsKept    = 12
)

// job is a plan, a build or a review while it runs, and its end.
type job struct {
	unstarted bool // ended at the question about its place
	answering bool // an answer is on its way from either view

	id       string
	kind     string // "plan", "build", "review", "design" or "check"
	title    string
	design   string // what came of it, for a design
	order    string // the whole order, including lines omitted from the title
	retry    string // original action when the job ends before it has a result
	with     With
	real     string // the Job of its events
	task     string // the planned task that it builds
	run      string // the run that it builds or reviews
	from     string // the run that it goes on from
	state    string // "running", "done", "stopped", "failed" or "left"
	text     string
	thinking bool
	writing  bool // the last sign of the engine was a piece of its text
	progress string
	steps    []Activity
	question *Question
	card     string
	failure  string
	button   Button
	started  time.Time
	ended    time.Time
	stopping bool
	cancel   context.CancelFunc
	todo     []Step
	helpers  []Step
	heard    time.Time // when the engine gave its last sign
	own      string    // the changes outside a run that it reviews
	no       bool      // the user said No, and nothing has followed yet
	mode     string    // the permission mode that the engine works in
	askedAt  time.Time // when question came
	settled  string    // the ID of the question that was answered last
	other    string    // the ID of the question whose answer was told from another window

	refused map[string][]string // by question that got a No: the steps that were under way then
	gone    map[string]Question // questions that the look saw closed before their answer was told
	review  *Review             // what it found, when that was told
	why     string              // why it was stopped, when the user did not do it
}

func (j *job) savedOrder() bool {
	return j.unstarted && j.retry == "build" && j.task == "" && j.real != ""
}

// take adds one event. The page's mu is held.
func (j *job) take(e Event, card string) {
	if e.Job != "" {
		j.real = e.Job
		if j.kind == "build" {
			j.run = e.Job
		}
	}
	if j.state != "running" || e.Kind == "" {
		return
	}
	if e.Kind == Asked && e.Question.Withdrawn {
		if j.question == nil || j.question.ID == e.Question.ID {
			j.question, j.settled = nil, e.Question.ID
		}
		return
	}
	if e.Kind == Answered {
		j.answered(e.Question.ID, e.Answer)
		return
	}
	if e.Kind == ModeIs {
		j.mode = e.Mode.Name
		return
	}
	j.heard = time.Now()
	if e.Kind == ActivityStep && e.Activity.State == "failed" {
		// What the user refused did not go wrong.
		if j.no || j.declined(e.Activity.key()) {
			e.Activity.State = "declined"
		}
	} else if e.Kind == ActivityStep || e.Kind == TextPiece || e.Kind == Asked {
		j.no = false
	}
	if e.Kind != Progress {
		j.progress = ""
	}
	j.writing = e.Kind == TextPiece
	switch e.Kind {
	case TextPiece:
		j.text += e.Text
		if n := len(j.text) - 4*textShown; n > 0 {
			j.text = strings.ToValidUTF8(j.text[n:], "")
		}
	case Thinking:
		j.thinking = e.On
	case Progress:
		j.progress = e.Text
	case ActivityStep:
		j.step(e.Activity)
	case Asked:
		if id := e.Question.ID; id != "" && (id == j.settled || j.question != nil && j.question.ID == id) {
			return // Jobs told it before
		}
		j.ask(e.Question, card)
	case ToDo:
		j.todo = e.Steps
	case Helpers:
		j.helpers = e.Steps
	case Finished:
		j.review, j.design = e.Review, e.Design
		if e.Stopped {
			if e.EndedByMarshal {
				if j.why = strings.TrimSpace(e.Text); j.why == "" {
					j.why = "Marshal was closed before it was done."
				}
			}
			j.end("stopped")
		} else {
			j.end("done")
		}
	case Failed:
		j.failure = e.Text
		j.unstarted = e.Left || e.Stopped
		if e.Stopped {
			j.end("stopped")
			return
		}
		if at, err := url.Parse(e.Button.Address); err == nil && (at.Scheme == "https" || at.Scheme == "http") && at.Host != "" {
			j.button = e.Button
		}
		if e.Left || j.no && len(j.steps) == 0 && j.text == "" {
			j.end("left") // the user said not now before anything had started
		} else {
			j.end("failed")
		}
	}
}

// answered takes the answer that was given in another window, as a press here does. The look
// at what runs may have closed the question already. An empty choice says that the other
// window's answer did not arrive.
func (j *job) answered(question, choice string) {
	if choice == "" {
		if j.other != question {
			return // nothing of that window was taken, or the answer from here has arrived
		}
		j.unsaid(question)
		if j.settled == question {
			j.settled = "" // Jobs tells it again
		}
		j.other = ""
		return
	}
	q, open := j.gone[question]
	if j.question != nil && j.question.ID == question {
		q, open = *j.question, true
		j.question, j.settled = nil, question
	}
	if !open {
		return // the press here that is told back, or a question that was never seen
	}
	delete(j.gone, question)
	j.other = question
	if at := slices.IndexFunc(q.Choices, func(c Choice) bool { return c.ID == choice }); at >= 0 {
		j.say(question, q.Choices[at].refuses())
	}
}

// overtaken closes the question that the look no longer finds, and keeps its choices for the
// answer that may still be told.
func (j *job) overtaken() {
	if j.gone == nil {
		j.gone = map[string]Question{}
	}
	j.gone[j.question.ID] = *j.question
	j.question = nil
}

func (j *job) ask(q Question, card string) {
	j.question, j.card, j.askedAt = &q, card, time.Now()
	if q.At.IsZero() {
		q.At = j.askedAt
	}
}

func (a Activity) key() string {
	if a.ID != "" {
		return a.ID
	}
	return a.Title
}

// say keeps what was answered to a question. A step that was refused stays so, whatever
// the user says to another question.
func (j *job) say(question string, no bool) {
	j.no = no
	if !no {
		delete(j.refused, question)
		return
	}
	if j.refused == nil {
		j.refused = map[string][]string{}
	}
	steps := j.refused[question]
	for _, s := range j.steps {
		if s.State == "started" {
			steps = append(steps, s.key())
		}
	}
	j.refused[question] = steps
}

// unsaid takes back a No to this question: the answer did not arrive.
func (j *job) unsaid(question string) {
	if _, no := j.refused[question]; no {
		delete(j.refused, question)
		j.no = false
	}
}

func (j *job) declined(step string) bool {
	for _, steps := range j.refused {
		if slices.Contains(steps, step) {
			return true
		}
	}
	return false
}

// after adds what an earlier sign of the same step has told and this one does not.
func (a Activity) after(s Activity) Activity {
	if a.Title == "" {
		a.Title = s.Title
	}
	if a.Output == "" {
		a.Output, a.Cut = s.Output, a.Cut || s.Cut
	}
	if a.Took == 0 {
		a.Took = s.Took
	}
	if a.Change == "" {
		a.Change = s.Change
	}
	return a
}

func (j *job) step(a Activity) {
	for i, s := range j.steps {
		if a.ID != "" && s.ID == a.ID || a.ID == "" && s.Title == a.Title && s.State == "started" {
			j.steps[i] = a.after(s)
			return
		}
	}
	j.steps = append(j.steps, a)
	if len(j.steps) > stepsShown {
		j.steps = j.steps[len(j.steps)-stepsShown:]
	}
}

// draw gives as much of the output as the page shows, the end of it, and the beginning of
// what was changed. An output that only repeats the change is left out.
func (a Activity) draw() map[string]any {
	text, cut, change := a.Output, a.Cut, a.Change
	if strings.TrimSpace(change) == "" {
		change = ""
	} else if strings.TrimSpace(text) == strings.TrimSpace(change) {
		text, cut = "", false
	}
	if n := len(text) - outputShown; n > 0 {
		text, cut = strings.ToValidUTF8(text[n:], ""), true
	}
	if len(change) > changeShown {
		whole := strings.TrimRight(change, "\n")
		change = strings.ToValidUTF8(change[:changeShown], "")
		if at := strings.LastIndexByte(change, '\n'); at > 0 {
			change = change[:at]
		}
		if left := strings.Count(whole, "\n") - strings.Count(change, "\n"); left > 0 {
			change += fmt.Sprintf("\n… and %d more lines", left)
		}
	}
	return map[string]any{"title": a.Title, "state": a.State, "output": text, "cut": cut, "tookMs": a.Took.Milliseconds(), "change": change}
}

func (j *job) end(state string) {
	j.state, j.ended = state, time.Now()
	j.thinking, j.writing, j.question, j.progress = false, false, nil, ""
	for i := range j.steps {
		if j.steps[i].State == "started" {
			j.steps[i].State = "done"
			if state != "done" {
				j.steps[i].State = "failed"
				if j.declined(j.steps[i].key()) {
					j.steps[i].State = "declined"
				}
			}
		}
	}
}

func (j *job) draw(started time.Time) map[string]any {
	text := []rune(j.text)
	if len(text) > textShown {
		text = text[len(text)-textShown:]
	}
	steps := []map[string]any{}
	for _, s := range j.steps {
		steps = append(steps, s.draw())
	}
	out := map[string]any{
		"id": j.id, "kind": j.kind, "title": j.title, "run": j.run, "task": j.task, "state": j.state,
		"engine": j.with.Engine, "model": j.with.Model, "text": string(text), "thinking": j.thinking, "writing": j.writing, "from": j.from,
		"progress": j.progress, "steps": steps, "failure": j.failure, "button": j.button, "started": started,
		"effort": j.with.Effort, "todo": append([]Step{}, j.todo...), "helpers": append([]Step{}, j.helpers...), "own": j.own != "", "tell": j.kind == "build" && j.real != "", "mode": j.mode,
	}
	if j.state == "running" && !j.heard.IsZero() {
		out["heard"] = j.heard
	}
	if !j.ended.IsZero() {
		out["ended"] = j.ended
	}
	if j.design != "" {
		out["design"] = j.design
	}
	if j.retry != "" && (j.state == "failed" || j.state == "stopped" || j.state == "left") {
		out["retry"] = j.retry
	}
	if j.order != "" {
		out["order"] = j.order
	}
	if j.why != "" {
		out["why"] = j.why
	}
	if j.review != nil {
		out["findings"] = append([]Finding{}, j.review.Findings...)
	}
	if j.question != nil {
		out["modeID"] = j.with.Mode
		out["question"] = map[string]any{"id": j.card, "since": j.question.At, "text": j.question.Text, "plan": strings.TrimSpace(j.question.Plan), "reason": strings.TrimSpace(j.question.Reason), "choices": j.question.Choices}
	}
	return out
}
