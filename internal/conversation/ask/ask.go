package ask

import (
	"errors"
	"sync"
)

// The sentences a user can read when an answer is not taken.
var (
	ErrNotOpen    = errors.New("This question is no longer open.")
	ErrAnswered   = errors.New("This question already has an answer.")
	ErrNoChoice   = errors.New("This is not one of the choices.")
	ErrNotReached = errors.New("The answer did not reach the engine. Please choose again.")
)

// Desk keeps the questions of one turn. A question stays open until it is
// answered or the turn ends; it never times out.
type Desk struct {
	mu        sync.Mutex
	closed    bool
	questions map[string]*question
}

type question struct {
	choices []string
	answer  string
	taken   bool
}

// New returns a desk without questions.
func New() *Desk { return &Desk{questions: map[string]*question{}} }

// Open notes a question and the ids of its choices, and calls tell, which must
// not call the desk. No answer is taken before tell has returned.
func (d *Desk) Open(id string, choices []string, tell func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.questions[id] = &question{choices: choices}
	tell()
}

// Answer takes exactly one answer and passes it down. Only when passing it down
// fails is the question open again. tell gets the answer before it is passed
// down, and "" when the question is open again; it is never called after Close
// and must not call the desk.
func (d *Desk) Answer(id, choice string, tell func(answer string), pass func() error) error {
	q, err := d.take(id, choice, tell)
	if err != nil {
		return err
	}
	if pass() == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	q.taken, q.answer = false, ""
	if !d.closed {
		tell("")
	}
	return ErrNotReached
}

func (d *Desk) take(id, choice string, tell func(string)) (*question, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	q := d.questions[id]
	if q == nil || d.closed {
		return nil, ErrNotOpen
	}
	if q.taken {
		return nil, ErrAnswered
	}
	for _, known := range q.choices {
		if known == choice {
			q.taken, q.answer = true, choice
			tell(choice)
			return q, nil
		}
	}
	return nil, ErrNoChoice
}

// Given returns the answer a question has got, or nothing.
func (d *Desk) Given(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if q := d.questions[id]; q != nil {
		return q.answer
	}
	return ""
}

// Close ends all questions and returns the answers given, by question id.
func (d *Desk) Close() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	answers := map[string]string{}
	for id, q := range d.questions {
		if q.taken {
			answers[id] = q.answer
		}
	}
	return answers
}
