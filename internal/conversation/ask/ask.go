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
	retired bool
	pass    func(string) error
}

// New returns a desk without questions.
func New() *Desk { return &Desk{questions: map[string]*question{}} }

// Open notes a question and the ids of its choices, and calls tell, which must
// not call the desk. No answer is taken before tell has returned.
func (d *Desk) Open(id string, choices []string, pass func(string) error, tell func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.questions[id] = &question{choices: choices, pass: pass}
	tell()
}

// Answer takes exactly one answer and passes it down. Only when passing it down
// fails is the question open again. tell gets the answer before it is passed
// down, and "" when the question is open again; it is never called after Close
// and must not call the desk.
func (d *Desk) Answer(id, choice string, tell func(answer string)) error {
	q, err := d.take(id, choice, tell)
	if err != nil {
		return err
	}
	if q.pass(choice) == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	q.taken, q.answer = false, ""
	if d.closed || q.retired {
		return ErrNotOpen
	}
	tell("")
	return ErrNotReached
}

func (d *Desk) take(id, choice string, tell func(string)) (*question, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	q := d.questions[id]
	if q == nil || d.closed || q.retired {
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

// Close ends all questions. No answer is taken any more.
func (d *Desk) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
}

// Retire stops accepting answers once the session ends. Already given answers stay.
func (d *Desk) Retire(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	q := d.questions[id]
	if q == nil || q.retired {
		return false
	}
	q.retired = true
	return !q.taken
}
