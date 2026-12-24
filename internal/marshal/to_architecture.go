package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/engines"
)

// openMap gives the architecture branch the project, a folder for its files and
// an engine that draws. It scans nothing.
func (r *root) openMap() (*architecture.Project, error) {
	keep, err := r.opened.Place("architecture")
	if err != nil {
		return nil, err
	}
	return r.architecture.Open(architecture.Needs{Folder: r.opened.Folder, Keep: keep, Converse: r.converse})
}

// converse opens an engine session for one text about the map and closes it after
// the reply.
func (r *root) converse(ctx context.Context, text string) (<-chan architecture.Event, func(question, choice string) error) {
	start := r.startOrLeading()
	s, failure := r.engines.Open(ctx, engines.Order{
		Engine: start.Engine, Folder: r.opened.Folder, Model: start.Model, Effort: start.Effort, AskFirst: r.askFirst(),
	})
	if failure != nil {
		out := make(chan architecture.Event, 1)
		out <- architecture.Event{Kind: architecture.KindFailed, Text: failure.Text}
		close(out)
		return out, nil
	}
	out := make(chan architecture.Event)
	go func() {
		defer close(out)
		defer func() { _ = r.engines.Close(s) }()
		for e := range r.engines.Send(ctx, s, engines.Message{Text: text}) {
			out <- toMapEvent(e)
		}
	}()
	return out, func(question, choice string) error { return failed(r.engines.Answer(s, question, choice)) }
}

func toMapEvent(e engines.Event) architecture.Event {
	switch e.Kind {
	case engines.KindText:
		return architecture.Event{Kind: architecture.KindText, Text: e.Text}
	case engines.KindThinking:
		return architecture.Event{Kind: architecture.KindThinking, Thinking: architecture.Thinking(e.Thinking)}
	case engines.KindActivity:
		return architecture.Event{Kind: architecture.KindActivity, Activity: architecture.Activity{
			ID: e.Activity.ID, Title: e.Activity.Title, State: string(e.Activity.State)}}
	case engines.KindQuestion:
		return architecture.Event{Kind: architecture.KindQuestion, Question: architecture.Question{
			ID: e.Question.ID, Text: e.Question.Text,
			Choices: convert(e.Question.Choices, func(c engines.Choice) architecture.Choice {
				return architecture.Choice{ID: c.ID, Label: c.Label}
			})}}
	case engines.KindFinished:
		return architecture.Event{Kind: architecture.KindFinished, Finished: architecture.Finished{
			Engine: e.Finished.Engine, Model: e.Finished.Model,
			TokensIn: int(e.Finished.TokensIn), TokensOut: int(e.Finished.TokensOut), Took: e.Finished.Duration}}
	}
	return architecture.Event{Kind: architecture.KindFailed, Text: e.Failed.Text}
}
