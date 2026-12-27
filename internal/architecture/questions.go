package architecture

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// asked is a question of the engine that waits for the user's click.
type asked struct {
	ctx    context.Context // of the reply it belongs to
	id     string          // the engine's own; it may come again in the next reply
	choice []Choice
	pass   func(question, choice string) error
	taken  bool // an answer is on its way
}

// Answer gives the user's click on a question that came out of CreateWith,
// ReadPartWith, StudyWith or PlanTreeWith.
// question is the ID in that event, choice the ID of one of its choices. An answer that the
// engine did not take may be given again.
func (p *Project) Answer(question, choice string) error {
	p.mu.Lock()
	q := p.asked[question]
	switch {
	case q == nil || q.ctx.Err() != nil:
		p.mu.Unlock()
		return errors.New("this question is no longer open")
	case q.taken:
		p.mu.Unlock()
		return errors.New("this question is answered already")
	case !slices.ContainsFunc(q.choice, func(c Choice) bool { return c.ID == choice }):
		p.mu.Unlock()
		return errors.New("this is not one of the choices of the question")
	}
	q.taken = true
	p.mu.Unlock()
	if err := q.pass(q.id, choice); err != nil {
		p.mu.Lock()
		q.taken = false
		p.mu.Unlock()
		return err
	}
	return nil
}

// keepQuestion keeps a question until it is withdrawn or its reply ends. The one it returns has an ID
// that no other question of this project has.
func (p *Project) keepQuestion(ctx context.Context, q Question, pass func(question, choice string) error) Question {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.count++
	own := fmt.Sprintf("map-%d", p.count)
	if p.asked == nil {
		p.asked = map[string]*asked{}
	}
	p.asked[own] = &asked{ctx: ctx, id: q.ID, choice: q.Choices, pass: pass}
	q.ID = own
	return q
}

// withdraw removes the click target before the window hears about it.
func (p *Project) withdraw(ids []string, engineID string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, id := range ids {
		if q := p.asked[id]; q != nil && q.id == engineID {
			delete(p.asked, id)
			return id
		}
	}
	return ""
}

// dropQuestions forgets the questions of a reply that has ended.
func (p *Project) dropQuestions(ids []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, id := range ids {
		delete(p.asked, id)
	}
}
