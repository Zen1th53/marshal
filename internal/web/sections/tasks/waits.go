package tasks

import (
	"slices"
	"strings"
	"time"
)

// Item is a job or a run that the user should know of.
type Item struct {
	ID    string // the job, or the run when it has none here
	Run   string
	Kind  string // "plan", "build" or "review"
	Title string
	Text  string // its question
	Card  string // names that question for an answer; ID is then the job
	// Plan, Reason and Choices are those of the question.
	Plan    string
	Reason  string
	Choices []Choice
	Start   bool
	Change  bool
	No      string
	State   string    // "done" or "failed", when it has ended
	At      time.Time // when it asked, or when it ended

	AccountGone bool // the chosen account is no longer available
}

// Questions are the jobs that wait for an answer.
func (p *Page) Questions() []Item {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Item
	for _, j := range p.jobs {
		if j.state == "running" && j.question != nil {
			item := Item{ID: j.id, Run: j.run, Kind: j.kind, Title: j.title, Text: j.question.Text, Card: j.card, At: j.question.At,
				Start: j.startQuestion(), Change: p.needs.AnswerJobWith != nil,
				Plan: strings.TrimSpace(j.question.Plan), Reason: strings.TrimSpace(j.question.Reason), Choices: j.question.Choices}
			if item.Start {
				for _, choice := range item.Choices {
					if choice.refuses() {
						item.No = choice.ID
					}
				}
			}
			out = append(out, item)
		}
	}
	return out
}

// Only the initial build question offers a different worker.
func (j *job) startQuestion() bool {
	choices := j.question.Choices
	return j.kind == "build" && strings.HasPrefix(j.question.Text, "Start a worker for this:") &&
		len(choices) == 2 && choices[0].refuses() != choices[1].refuses()
}

// Answers reports whether a question can be answered here.
func (p *Page) Answers() bool { return p.needs.AnswerJob != nil || p.needs.AnswerJobWith != nil }

// Finished are the runs that wait for an Accept or a Decline.
func (p *Page) Finished() []Item {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Item
	for _, r := range p.runs {
		pending := r.Tree != nil && (r.Tree.Refused || r.Tree.Unclear) || r.CanUndoJoin && p.needs.UndoJoin != nil || !r.CanUndoJoin && r.needsConnection() && p.needs.JoinBranch != nil
		result := pending && (r.State == RunFailed || r.State == RunFinished || r.treeChoice()) && !p.cut(r) && !p.held(r) && !p.goesOn(r) && r.Next == ""
		if result || p.waitsForWord(r) && (p.needs.Accept != nil || p.needs.Decline != nil) {
			out = append(out, Item{ID: r.ID, Run: r.ID, Kind: "build", State: r.State, Title: name(r.Task)})
		}
	}
	return out
}

// waitsForWord is the one rule by which everything counts the results that wait for
// the user: it is built, it changed something, and no other run took its place. One
// that was stopped, failed or was declined did not take it. It needs mu.
func (p *Page) waitsForWord(r Run) bool {
	if r.Empty || p.goesOn(r) || (r.State != RunFinished && (!r.treeChoice() || p.held(r) || p.cut(r))) {
		return false
	}
	return r.Next == "" || slices.ContainsFunc(p.runs, func(next Run) bool {
		return next.ID == r.Next && !next.treeChoice() && (next.State == RunStopped || next.State == RunFailed || next.State == RunDeclined)
	})
}

// lastTry is the last run that did the task of r anew, or went on with it. It needs mu.
func (p *Page) lastTry(r Run) (last Run, there bool) {
	for _, later := range p.runs {
		if later.ID != r.ID && later.Started.After(r.Started) && sameTask(later.Task, r.Task) && (!there || later.Started.After(last.Started)) {
			last, there = later, true
		}
	}
	return last, there
}

func sameTask(a, b Task) bool {
	if a.ID != "" || b.ID != "" {
		return a.ID == b.ID
	}
	return a.Do == b.Do && a.Title == b.Title
}

// replaced is the run in whose row an earlier try stands, or empty: one that did not finish
// and that somebody went on with, or that came to nothing before the same task was done
// anew. It needs mu.
func (p *Page) replaced(r Run) string {
	if !p.tried(r) {
		return ""
	}
	at := slices.IndexFunc(p.runs, func(next Run) bool { return next.ID == r.Next })
	for seen := []string{r.ID}; at >= 0; {
		next := p.runs[at]
		if slices.Contains(seen, next.ID) {
			return ""
		}
		if next.Next == "" || !p.tried(next) {
			return next.ID
		}
		seen = append(seen, next.ID)
		if at = slices.IndexFunc(p.runs, func(k Run) bool { return k.ID == next.Next }); at < 0 {
			return next.ID
		}
	}
	if r.Files > 0 || r.Added+r.Removed > 0 {
		return ""
	}
	last, _ := p.lastTry(r)
	return last.ID
}

// tried reports whether r did not finish and does not wait for the user. It needs mu.
func (p *Page) tried(r Run) bool {
	return !r.treeChoice() && (r.State == RunFailed || r.State == RunStopped) && !p.held(r) && !p.cut(r)
}

const (
	closedWords = "Marshal was closed"
	cutKept     = 7 * 24 * time.Hour // after that a worker that was cut off is history
)

// cut is the one rule for a worker that was cut off by the end of Marshal: the user has to
// say how it goes on, until somebody works on it again or it is declined. It needs mu.
func (p *Page) cut(r Run) bool {
	if r.CutOff {
		return !p.goesOn(r)
	}
	if r.State != RunStopped || !strings.HasPrefix(r.Why, closedWords) || r.Next != "" || p.goesOn(r) {
		return false
	}
	ended := r.Ended
	if ended.IsZero() {
		ended = r.Started
	}
	_, again := p.lastTry(r)
	return !again && time.Since(ended) < cutKept
}

// Cut are the runs that the end of Marshal cut off and that wait for the user's choice.
func (p *Page) Cut() []Item { return p.items(p.cut) }

// items are the runs of which it holds.
func (p *Page) items(holds func(Run) bool) []Item {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Item
	for _, r := range p.runs {
		if holds(r) {
			out = append(out, Item{AccountGone: r.AccountGone, ID: r.ID, Run: r.ID, Kind: "build", Title: name(r.Task)})
		}
	}
	return out
}

// goesOn reports whether a worker is being sent on with a run just now. It needs mu.
func (p *Page) goesOn(r Run) bool {
	return slices.ContainsFunc(p.jobs, func(j *job) bool { return j.from == r.ID && j.state == "running" })
}

// held is the one rule for work stopped by a limit or a missing account: the user has to say
// how it goes on, until somebody works on it again. It needs mu.
func (p *Page) held(r Run) bool {
	if r.AtLimit {
		return !p.goesOn(r)
	}
	if r.State != RunFailed || (r.Limit == nil && !r.AccountGone) || r.Next != "" || p.needs.GoOn == nil && p.needs.GoOnAfter == nil || p.goesOn(r) {
		return false
	}
	_, again := p.lastTry(r)
	return !again
}

// Held are the runs stopped by a limit or a missing account and that wait for the user's choice.
func (p *Page) Held() []Item { return p.items(p.held) }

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

func (t TreeCheck) breaks() []string {
	var lines []string
	if t.First != "" {
		lines = append(lines, t.First)
	}
	for _, f := range t.Findings {
		if f.Text != "" && !f.Existing && !f.Unknown && f.Text != t.First {
			lines = append(lines, f.Text)
		}
	}
	return lines
}

func (r Run) treeChoice() bool {
	return r.Tree != nil && r.Tree.Refused && !r.Joining && !r.Empty && (r.State == RunFailed || r.State == RunFinished || r.State == RunStopped) && r.Next == ""
}

// unconnected reports whether the branch still waits to be connected: what an engine wrote about
// it then is not the word of one that connected it. The run itself is asked, because a row with
// findings offers no connection and an opened run does not say what can be taken back.
func (r Run) unconnected() bool {
	return r.needsConnection() && !r.CanUndoJoin && r.State != RunAccepted
}

func (r Run) needsConnection() bool {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(r.Join), ".!")) {
	case "", "none", "none needed", "no connection needed":
		return false
	}
	return true
}

// unbuilt says that an Accept would leave the user's branch not building. While the branch is
// connected anew, what is known is of the earlier connection.
func (r Run) unbuilt() bool {
	return r.Unbuilt && !r.Joining && (r.State == RunFinished || r.State == RunStopped || r.State == RunFailed)
}
