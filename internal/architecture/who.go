package architecture

import (
	"context"
	"errors"
)

// asking sends a text to the engine that does one piece of work.
type asking = func(ctx context.Context, text string) (<-chan Event, func(question, choice string) error)

// Who tells who draws a map or reads a part when nobody is named, so that a window can
// say it before the start. known is false when it cannot be told. To get exactly this
// one, give it to CreateWith or ReadPartWith.
func (p *Project) Who() (who Worker, known bool) {
	if p.who == nil || p.converseWith == nil {
		return Worker{}, false
	}
	who = p.who()
	return who, who.Engine != ""
}

// worker settles once who does a piece of work, so that all its texts go to the same
// one. ask is nil when no engine is connected.
func (p *Project) worker(chosen Worker) (who Worker, ask asking, err error) {
	if p.converseWith == nil {
		if chosen != (Worker{}) {
			return Worker{}, nil, errors.New("no engine can be chosen for this work")
		}
		return Worker{}, p.converse, nil
	}
	if who = chosen; who == (Worker{}) {
		who, _ = p.Who()
	}
	return who, func(ctx context.Context, text string) (<-chan Event, func(question, choice string) error) {
		return p.converseWith(ctx, who, text)
	}, nil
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
