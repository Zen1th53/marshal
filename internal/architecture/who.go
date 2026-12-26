package architecture

import (
	"context"
	"errors"
	"strings"
)

// asking sends a text to the engine that does one piece of work.
type asking = func(ctx context.Context, text string) (<-chan Event, func(question, choice string) error)

// worker settles once who does a piece of work, so that all its texts go to the same
// one. ask is nil when no engine is connected.
func (p *Project) worker(chosen Worker) (who Worker, ask asking) {
	if p.converseWith == nil {
		return chosen, nil
	}
	if who = chosen; who == (Worker{}) && p.who != nil {
		who = p.who()
	}
	return who, func(ctx context.Context, text string) (<-chan Event, func(question, choice string) error) {
		return p.converseWith(ctx, who, text)
	}
}

// reply sends a text and collects the whole answer; what is not text goes to the user.
func (p *Project) reply(ctx context.Context, ask asking, text string, facts *Finished, pass func(Event)) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	events, answer := ask(ctx, text)
	var questions []string
	defer func() {
		cancel()
		p.dropQuestions(questions)
		go func() { // the engine's side must not wait for a reader
			for range events {
			}
		}()
	}()
	var b strings.Builder
	for e := range events {
		if ctx.Err() != nil {
			continue // stopped; the reply is still read to its end
		}
		switch e.Kind {
		case KindText:
			b.WriteString(e.Text) // JSON; the user never sees it
		case KindFinished:
			facts.Engine, facts.Model = e.Finished.Engine, e.Finished.Model
			facts.TokensIn, facts.TokensOut = facts.TokensIn+e.Finished.TokensIn, facts.TokensOut+e.Finished.TokensOut
			return b.String(), nil
		case KindFailed:
			return "", errors.New(e.Text)
		case KindWithdrawn:
			if id := p.withdraw(questions, e.Question.ID); id != "" {
				pass(Event{Kind: KindWithdrawn, Question: Question{ID: id}})
			}
		case KindQuestion:
			e.Question = p.keepQuestion(ctx, e.Question, answer) // before the user can click
			questions = append(questions, e.Question.ID)
			pass(e)
		default:
			pass(e)
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "", errors.New("the engine stopped without an answer")
}

// named begins a sentence about who works.
func named(who Worker) string {
	switch {
	case who.EngineName == "":
		return "The engine"
	case who.ModelName == "":
		return who.EngineName
	}
	return who.EngineName + " / " + who.ModelName
}

// lines gives a way to say this branch's own lines, and one to hand on the engine's
// events. When the engine takes its own line away, the last one of this branch comes
// back, so that who works stays on the screen.
func lines(tell func(Event)) (say func(line string), pass func(Event)) {
	last := ""
	return func(line string) {
			last = line
			tell(Event{Kind: KindProgress, Text: line})
		}, func(e Event) {
			if e.Kind == KindProgress && e.Text == "" {
				e.Text = last
			}
			tell(e)
		}
}
