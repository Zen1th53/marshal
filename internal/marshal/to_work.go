package marshal

import (
	"context"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// needsOfWork is what the work branch needs, answered by the engines and the
// project branch. With a state folder of its own a trial keeps its workers there
// too; otherwise the work branch has its own place for them, because worktrees
// can hold links, which do not belong in the state folder of a user.
func (r *root) needsOfWork(state string) work.Needs {
	needs := work.Needs{
		Folder: r.opened.Folder,
		Start:  func() work.EngineChoice { return work.EngineChoice(r.startOrLeading()) },
		Store: work.Store{
			Save: func(w work.Record) error {
				return r.opened.Put(project.Record{Kind: w.Kind, Key: w.Key, Bytes: w.Data, Time: w.Time})
			},
			Load: func(kind, key string) (work.Record, bool, error) {
				p, found, err := r.opened.Get(kind, key)
				return toWorkRecord(p), found, err
			},
			List: func(kind string) ([]work.Record, error) {
				all, err := r.opened.List(kind)
				return convert(all, toWorkRecord), err
			},
		},
		Engine: work.Engine{
			OpenTelling: func(ctx context.Context, folder string, c work.EngineChoice, say func(line string)) (work.Session, error) {
				s, failure := r.engines.OpenTelling(ctx, engines.Order{
					Engine: c.Engine, Folder: folder, Model: c.Model, Effort: c.Effort, AskFirst: r.askFirst(),
				}, say)
				if failure != nil {
					return nil, &work.Failure{Text: failure.Text, Button: toWorkButton(failure.Button)}
				}
				return s, nil
			},
			Send: func(ctx context.Context, s work.Session, m work.Message) <-chan work.Event {
				return relay(r.engines.Send(ctx, s.(engines.Session), engines.Message{
					Text:  m.Text,
					Files: convert(m.Files, func(f work.File) engines.File { return engines.File{Path: f.Path, Name: f.Name} }),
				}), toWorkEvent)
			},
			Answer: func(s work.Session, question, choice string) error {
				return failed(r.engines.Answer(s.(engines.Session), question, choice))
			},
			Cancel: func(s work.Session) error {
				r.engines.Cancel(s.(engines.Session))
				return nil
			},
			Close: func(s work.Session) { _ = r.engines.Close(s.(engines.Session)) },
		},
	}
	if state != "" {
		needs.WorkersFolder = filepath.Join(state, "worktrees")
	}
	return needs
}

func toWorkRecord(p project.Record) work.Record {
	return work.Record{Kind: p.Kind, Key: p.Key, Data: p.Bytes, Time: p.Time}
}

func toWorkEvent(e engines.Event) work.Event {
	switch e.Kind {
	case engines.KindText:
		return work.Event{Kind: work.TextPiece, Text: e.Text}
	case engines.KindThinking:
		return work.Event{Kind: work.Thinking, On: e.Thinking.On, Text: e.Thinking.Text}
	case engines.KindActivity:
		return work.Event{Kind: work.ActivityStep, Activity: work.Activity{
			ID: e.Activity.ID, Title: e.Activity.Title, State: toWorkState[e.Activity.State]}}
	case engines.KindQuestion:
		return work.Event{Kind: work.Asked, Question: work.Question{
			ID: e.Question.ID, Text: e.Question.Text,
			Choices: convert(e.Question.Choices, func(c engines.Choice) work.Choice { return work.Choice{ID: c.ID, Label: c.Label} })}}
	case engines.KindFinished:
		return work.Event{Kind: work.Finished, Facts: work.Facts{
			Engine: e.Finished.Engine, Model: e.Finished.Model,
			TokensIn: e.Finished.TokensIn, TokensOut: e.Finished.TokensOut, Duration: e.Finished.Duration}}
	}
	if e.Failed.Stopped {
		return work.Event{Kind: work.Finished, Stopped: true}
	}
	return work.Event{Kind: work.Failed, Text: e.Failed.Text, Button: toWorkButton(e.Failed.Button)}
}

var toWorkState = map[engines.State]work.ActivityState{
	engines.Started: work.ActivityStarted,
	engines.Done:    work.ActivityDone,
	engines.Broken:  work.ActivityFailed,
}

func toWorkButton(b *engines.Button) *work.Button {
	if b == nil {
		return nil
	}
	return &work.Button{Title: b.Label, Address: b.Page}
}
