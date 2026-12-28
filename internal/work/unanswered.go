package work

import (
	"context"
	"regexp"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/work/connect"
)

// An engine can ask the user and end its turn without waiting for the answer. The question goes with
// the turn then, mostly before anybody could read it. Marshal keeps it open and gives the answer to
// the engine as its next message.

// unanswered is such a question, with what takes its answer.
type unanswered struct {
	Question
	click chan string
}

// askAgain asks what the engine did not wait for, and returns the message with the answer. It is
// empty when the user skips it, stops the work or writes to the engine instead.
func (h *Head) askAgain(ctx context.Context, j *job, q Question) string {
	left := &unanswered{Question: q, click: make(chan string, 1)}
	left.ID, left.At = "again-"+newID(), time.Now() // a window has closed the first one for good
	j.mu.Lock()
	if len(j.words) > 0 || j.paused {
		j.mu.Unlock()
		return ""
	}
	j.left, j.asked = left, []Question{left.Question}
	j.mu.Unlock()
	h.awake.Works(j.id, false) // it waits for the user
	j.tell(Event{Kind: Asked, Question: left.Question})
	h.changed()
	choice := ""
wait:
	for {
		select {
		case choice = <-left.click:
			break wait
		case <-ctx.Done():
			break wait
		case <-j.poke:
			j.mu.Lock()
			words := len(j.words) > 0 || j.paused
			j.mu.Unlock()
			if words {
				ring(j.poke) // it is for whoever reads the words
				break wait
			}
		}
	}
	j.mu.Lock()
	j.left = nil
	if ctx.Err() == nil { // else as with every question that a stop leaves behind
		j.asked = nil
	}
	j.mu.Unlock()
	h.awake.Works(j.id, true)
	if choice == "" {
		j.tell(Event{Kind: Withdrawn, Question: Question{ID: left.ID}})
	}
	h.changed()
	at := slices.IndexFunc(q.Choices, func(c Choice) bool { return c.ID == choice })
	if at < 0 || q.Choices[at].No {
		return ""
	}
	return "You asked the user: \"" + q.Text + "\" You ended before the answer came. The user chose: \"" + q.Choices[at].Label + "\". Take that into account and bring your task to its end."
}

// answers takes the answer to the question of askAgain. mine is false for another one.
func (j *job) answers(question, choice string) (mine bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.left == nil || j.left.ID != question || j.ended || !slices.ContainsFunc(j.left.Choices, func(c Choice) bool { return c.ID == choice }) {
		return false
	}
	j.allow(j.left.Question, choice)
	j.left.click <- choice // it has room for the one
	j.left, j.asked = nil, nil
	return true
}

// The words of a question and its choices are the engine's own, so only what is surely a yes to an
// edit counts as one.
var (
	saysYes   = regexp.MustCompile(`(?i)^\W*(?:yes|allow|ok|okay|go ahead|approve)(?:\s+(?:once|it|this|that))?\W*$`)
	yesTo     = regexp.MustCompile(`(?i)^\W*(?:yes|allow|ok|okay|go ahead|approve|edit|change|modify|update)\b`)
	mayIEdit  = regexp.MustCompile(`(?i)\b(?:may|can|could|should|shall) I (?:also |please |now )?(?:edit|change|modify|update|rewrite)\b[^?]*`)
	butNotAll = regexp.MustCompile(`(?i)\b(?:no|not|never|without|except|but|keep|leave|stays?|unchanged)\b|n['’]t\b`)
)

// allow notes the files that the user has let the engine change with this answer: those that the
// chosen words name, or those of the question when the words only say yes. Hold j.mu.
func (j *job) allow(q Question, choice string) {
	at := slices.IndexFunc(q.Choices, func(c Choice) bool { return c.ID == choice })
	if at < 0 || q.Choices[at].No {
		return
	}
	text := q.Choices[at].Label
	if saysYes.MatchString(text) {
		text = mayIEdit.FindString(q.Text)
	} else if !yesTo.MatchString(text) {
		return
	}
	if !butNotAll.MatchString(text) {
		j.allowed = append(j.allowed, connect.OrderedFiles(j.scope.Folder, text)...)
	}
}

func (j *job) mayChange() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.allowed)
}
