package marshal

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
)

// What the conversation branch needs, answered by the engines and the project
// branch.

func (r *root) engineOfConversation() conversation.Engine {
	return conversation.Engine{
		Open: func(ctx context.Context, c conversation.EngineChoice) (conversation.Session, error) {
			s, failure := r.engines.Open(ctx, engines.Order{Engine: c.Engine, Folder: r.opened.Folder, Model: c.Model, Effort: c.Effort})
			if failure != nil {
				return nil, failed(failure)
			}
			return s, nil
		},
		Send: func(ctx context.Context, s conversation.Session, m conversation.EngineMessage) <-chan conversation.Event {
			return relay(r.engines.Send(ctx, s.(engines.Session), engines.Message{
				Text:  m.Text,
				Files: convert(m.Files, func(f conversation.File) engines.File { return engines.File{Path: f.Path, Name: f.Name} }),
			}), fromEngine)
		},
		Answer: func(s conversation.Session, question, choice string) error {
			return failed(r.engines.Answer(s.(engines.Session), question, choice))
		},
		Cancel: func(s conversation.Session) error {
			r.engines.Cancel(s.(engines.Session))
			return nil
		},
		Close: func(s conversation.Session) { _ = r.engines.Close(s.(engines.Session)) },
	}
}

func (r *root) storeOfConversation() conversation.Store {
	return conversation.Store{
		Save: func(c conversation.Record) error {
			return r.opened.Put(project.Record{Kind: c.Kind, Key: c.Key, Bytes: c.Data, Time: c.Time})
		},
		Load: func(kind, key string) (conversation.Record, bool, error) {
			p, found, err := r.opened.Get(kind, key)
			return fromRecord(p), found, err
		},
		List: func(kind string) ([]conversation.Record, error) {
			all, err := r.opened.List(kind)
			return convert(all, fromRecord), err
		},
		Delete: r.opened.Delete,
	}
}

func fromRecord(p project.Record) conversation.Record {
	return conversation.Record{Kind: p.Kind, Key: p.Key, Data: p.Bytes, Time: p.Time}
}

// failed is a failure as an error, and nil when there is none.
func failed(f *engines.Failure) error {
	if f == nil {
		return nil
	}
	return errors.New(f.Text)
}

func fromEngine(e engines.Event) conversation.Event {
	switch e.Kind {
	case engines.KindText:
		return conversation.Event{Kind: conversation.TextPiece, Text: e.Text}
	case engines.KindThinking:
		return conversation.Event{Kind: conversation.Thinking, On: e.Thinking.On, Text: e.Thinking.Text}
	case engines.KindActivity:
		return conversation.Event{Kind: conversation.ActivityStep, Activity: conversation.Activity{
			ID: e.Activity.ID, Title: e.Activity.Title, State: activityFromEngine[e.Activity.State]}}
	case engines.KindQuestion:
		return conversation.Event{Kind: conversation.Asked, Question: conversation.Question{
			ID: e.Question.ID, Text: e.Question.Text,
			Choices: convert(e.Question.Choices, func(c engines.Choice) conversation.Choice {
				return conversation.Choice{ID: c.ID, Label: c.Label}
			})}}
	case engines.KindFinished:
		return conversation.Event{Kind: conversation.Finished, Facts: conversation.Facts{
			Engine: e.Finished.Engine, Model: e.Finished.Model,
			TokensIn: int(e.Finished.TokensIn), TokensOut: int(e.Finished.TokensOut), Duration: e.Finished.Duration}}
	}
	return conversation.Event{Kind: conversation.Failed, Text: e.Failed.Text}
}

var activityFromEngine = map[engines.State]conversation.ActivityState{
	engines.Started: conversation.ActivityStarted,
	engines.Done:    conversation.ActivityDone,
	engines.Broken:  conversation.ActivityFailed,
}
