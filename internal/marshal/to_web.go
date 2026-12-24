package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/web"
)

// What the Web window needs, answered by the conversation, the engines and the
// project branch.

func (r *root) needsOfWeb() web.Needs {
	return web.Needs{
		Send: func(ctx context.Context, m web.Message) <-chan web.Event {
			return relay(r.take(ctx, conversation.Message{
				Conversation: m.Conversation, Text: m.Text,
				Files:  convert(m.Files, func(f web.File) conversation.File { return conversation.File{Path: f.Path, Name: f.Name} }),
				Engine: m.Engine, Model: m.Model, Effort: m.Effort,
			}), toWebEvent)
		},
		Answer: r.conversation.Answer,
		Stop:   r.conversation.Stop,
		Conversations: func() ([]web.Summary, error) {
			all, err := r.conversation.Conversations()
			return convert(all, func(s conversation.Summary) web.Summary {
				return web.Summary{ID: s.ID, Title: s.Title, Last: s.Last}
			}), err
		},
		Open: func(id string) ([]web.Turn, error) {
			c, err := r.conversation.Open(id)
			return convert(c.Turns, toWebTurn), err
		},
		Find: func(text string) ([]web.Found, error) {
			all, err := r.conversation.Find(text)
			return convert(all, func(f conversation.Found) web.Found {
				return web.Found{Conversation: f.Conversation, Title: f.Title, Excerpt: f.Excerpt}
			}), err
		},
		Rename: r.conversation.Rename,
		Delete: r.conversation.Delete,
		Engines: func(ctx context.Context) ([]web.Engine, error) {
			all, err := r.offers(ctx)
			return convert(all, toWebEngine), err
		},
		Project: func() (web.Project, error) {
			return web.Project{Name: r.opened.Name, Folder: r.opened.Folder}, nil
		},
	}
}

func toWebEngine(o offer) web.Engine {
	return web.Engine{ID: o.engine.Name, Model: o.models.Usual, Models: convert(o.models.List, func(m engines.Model) web.Model {
		return web.Model{ID: m.ID, Name: m.Name, Meaning: m.About, Effort: m.UsualEffort,
			Efforts: convert(m.Efforts, func(e engines.Effort) web.Effort { return web.Effort{ID: e.ID, Name: e.Name} })}
	})}
}

var (
	toWebKind = map[conversation.EventKind]web.EventKind{
		conversation.TextPiece:    web.TextPiece,
		conversation.Thinking:     web.Thinking,
		conversation.ActivityStep: web.ActivityStep,
		conversation.Asked:        web.Asked,
		conversation.Finished:     web.Finished,
		conversation.Failed:       web.Failed,
		conversation.Progress:     web.Progress,
	}
	toWebActivityState = map[conversation.ActivityState]string{
		conversation.ActivityStarted: web.ActivityStarted,
		conversation.ActivityDone:    web.ActivityDone,
		conversation.ActivityFailed:  web.ActivityFailed,
	}
	toWebTurnState = map[conversation.TurnState]string{
		conversation.TurnRunning:  web.TurnRunning,
		conversation.TurnFinished: web.TurnFinished,
		conversation.TurnStopped:  web.TurnStopped,
		conversation.TurnFailed:   web.TurnFailed,
	}
)

func toWebEvent(e conversation.Event) web.Event {
	out := web.Event{
		Kind: toWebKind[e.Kind], Conversation: e.Conversation, Text: e.Text, On: e.On,
		Activity: toWebActivity(e.Activity), Question: toWebQuestion(e.Question),
		Facts: toWebFacts(e.Facts), Stopped: e.Stopped,
	}
	if e.Kind == conversation.Failed && e.Button != nil {
		out.Kind, out.Button = web.FailedWithButton, web.Button{Title: e.Button.Title, Address: e.Button.Address}
	}
	return out
}

func toWebActivity(a conversation.Activity) web.Activity {
	return web.Activity{ID: a.ID, Title: a.Title, State: toWebActivityState[a.State]}
}

func toWebQuestion(q conversation.Question) web.Question {
	return web.Question{ID: q.ID, Text: q.Text, Answer: q.Answer,
		Choices: convert(q.Choices, func(c conversation.Choice) web.Choice { return web.Choice{ID: c.ID, Label: c.Label} })}
}

func toWebFacts(f conversation.Facts) web.Facts {
	return web.Facts{Engine: f.Engine, Model: f.Model, TokensIn: f.TokensIn, TokensOut: f.TokensOut, Duration: f.Duration, Sent: f.Sent}
}

func toWebTurn(t conversation.Turn) web.Turn {
	return web.Turn{
		ID: t.ID, Text: t.Text,
		Files:  convert(t.Files, func(f conversation.File) web.File { return web.File{Path: f.Path, Name: f.Name} }),
		Engine: t.Engine, Model: t.Model, Effort: t.Effort,
		Reply: convert(t.Reply, toWebPart), State: toWebTurnState[t.State], Failure: t.Failure, Facts: toWebFacts(t.Facts),
	}
}

func toWebPart(p conversation.Part) web.Part {
	out := web.Part{Text: p.Text}
	if p.Activity != nil {
		a := toWebActivity(*p.Activity)
		out.Activity = &a
	}
	if p.Question != nil {
		q := toWebQuestion(*p.Question)
		out.Question = &q
	}
	return out
}
