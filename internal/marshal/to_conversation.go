package marshal

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/project"
)

// What the conversation branch needs, answered by the engines and the project
// branch.

func (r *root) needsOfConversation() conversation.Needs {
	return conversation.Needs{
		Engine: r.engineOfConversation(),
		Store:  r.storeOfConversation(),
		Start: func() conversation.EngineChoice {
			start := r.startOrLeading()
			return conversation.EngineChoice{Engine: start.Engine, Model: start.Model, Effort: start.Effort}
		},
		StartMode: r.startMode,
		Known: func() string {
			known, _ := r.memory.ForNewSession(3000) // the text is good also with an error
			return known
		},
	}
}

func (r *root) engineOfConversation() conversation.Engine {
	return conversation.Engine{
		OpenTelling: func(ctx context.Context, c conversation.EngineChoice, say func(line string)) (conversation.Session, error) {
			t := newTalk()
			s, failure := r.engines.OpenTelling(ctx, engines.Order{
				Engine: c.Engine, Folder: r.opened.Folder, Model: c.Model, Effort: c.Effort,
				Tools: r.toolServers(c.Conversation), Mode: c.PermissionMode, ModesChanged: t.wake,
			}, say)
			if failure != nil {
				return nil, &conversation.Failure{Text: failure.Text, Button: toButton(failure.Button)}
			}
			t.session = s
			t.knows(cmp.Or(c.PermissionMode, r.engines.Modes(s).Now))
			return t, nil
		},
		SetMode: func(ctx context.Context, s conversation.Session, mode string) error {
			t := s.(*talk)
			if _, failure := r.engines.SetMode(ctx, t.session, mode); failure != nil {
				return &conversation.Failure{Text: failure.Text, Button: toButton(failure.Button)}
			}
			t.knows(mode) // when the engine took another one, the reply tells it
			return nil
		},
		Notes: func(s conversation.Session) []string {
			notes := r.engines.Notes(s.(*talk).session)
			for _, sentence := range notes {
				r.note("engine", sentence)
			}
			return notes
		},
		Alive: func(s conversation.Session) bool { return r.engines.Alive(s.(*talk).session) },
		Send: func(ctx context.Context, s conversation.Session, m conversation.EngineMessage) <-chan conversation.Event {
			t := s.(*talk)
			return r.withModes(t, r.engines.Send(ctx, t.session, engines.Message{
				Text:    m.Text,
				Files:   convert(m.Files, func(f conversation.File) engines.File { return engines.File{Path: f.Path, Name: f.Name} }),
				Context: true,
			}))
		},
		Answer: func(s conversation.Session, question, choice string) error {
			return failed(r.engines.Answer(s.(*talk).session, question, choice))
		},
		Cancel: func(s conversation.Session) error {
			r.engines.Cancel(s.(*talk).session)
			return nil
		},
		Close: func(s conversation.Session) { _ = r.engines.Close(s.(*talk).session) },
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

func toButton(b *engines.Button) *conversation.Button {
	if b == nil {
		return nil
	}
	return &conversation.Button{Title: b.Label, Address: b.Page}
}

func fromEngine(e engines.Event) conversation.Event {
	switch e.Kind {
	case engines.KindText:
		return conversation.Event{Kind: conversation.TextPiece, Text: e.Text}
	case engines.KindThinking:
		return conversation.Event{Kind: conversation.Thinking, On: e.Thinking.On, Text: e.Thinking.Text}
	case engines.KindActivity:
		return conversation.Event{Kind: conversation.ActivityStep, Activity: conversation.Activity{
			ID: e.Activity.ID, Title: titled(e.Activity.Title), State: activityFromEngine[e.Activity.State]}}
	case engines.KindQuestion:
		return conversation.Event{Kind: conversation.Asked, Question: conversation.Question{
			ID: e.Question.ID, Text: e.Question.Text,
			Choices: convert(e.Question.Choices, func(c engines.Choice) conversation.Choice {
				return conversation.Choice{ID: c.ID, Label: c.Label, No: c.No}
			})}}
	case engines.KindContext:
		return conversation.Event{Kind: conversation.ContextFilled, Context: conversation.Context{Used: int(e.Context.Used), Size: int(e.Context.Size)}}
	case engines.KindFinished:
		return conversation.Event{Kind: conversation.Finished, Facts: conversation.Facts{
			Engine: e.Finished.Engine, Model: e.Finished.Model,
			TokensIn: int(e.Finished.TokensIn), TokensOut: int(e.Finished.TokensOut), Duration: e.Finished.Duration}}
	}
	return conversation.Event{Kind: conversation.Failed, Text: e.Failed.Text, Button: toButton(e.Failed.Button),
		Facts: conversation.Facts{Engine: e.Failed.Engine, Model: e.Failed.Model}}
}

var activityFromEngine = map[engines.State]conversation.ActivityState{
	engines.Started: conversation.ActivityStarted,
	engines.Done:    conversation.ActivityDone,
	engines.Broken:  conversation.ActivityFailed,
}

// titled gives the use of a memory tool the memory branch's own words. The engines
// name it "marshal-memory: memory_recall", or as Antigravity does.
func titled(title string) string {
	for _, server := range []string{"marshal-memory: ", "mcp_marshal-memory_"} {
		if tool, ok := strings.CutPrefix(title, server); ok {
			if words := memory.ToolTitle(tool, nil); words != "" {
				return words
			}
		}
	}
	return title
}
