package marshal

import (
	"context"
	"strings"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// What the terminal window needs, answered by the conversation, the engines and
// the project branch.

// needsOfTerminal is called once for the window. browse opens a page in the
// browser; when it is nil the window shows the address.
func (r *root) needsOfTerminal(browse func(address string) error) terminal.Needs {
	needs := terminal.Needs{
		Send: func(ctx context.Context, m terminal.Message) <-chan terminal.Event {
			return relay(withoutProgress(r.take(ctx, conversation.Message{
				Conversation: m.Conversation, Text: m.Text,
				Files:  convert(m.Files, func(f terminal.File) conversation.File { return conversation.File{Path: f.Path, Name: f.Name} }),
				Engine: m.Engine, Model: m.Model, Effort: m.Effort,
			})), toTerminalEvent)
		},
		AnswerIn: func(_ context.Context, conversation, question, choice string) error {
			return r.conversation.Answer(conversation, question, choice)
		},
		Press: func(_ context.Context, b terminal.Button) string {
			if browse == nil || browse(b.Does) != nil {
				return "The page is at " + b.Does
			}
			return ""
		},
		Conversations: func(_ context.Context, find string) ([]terminal.Conversation, error) {
			return r.conversationsOfTerminal(find)
		},
		OpenConversation: func(_ context.Context, id string) ([]terminal.Past, error) {
			c, err := r.conversation.Open(id)
			var past []terminal.Past
			for _, t := range c.Turns {
				past = append(past, toTerminalPast(t)...)
			}
			return past, err
		},
		Engines: func(ctx context.Context) ([]terminal.Engine, terminal.Choice, error) {
			all, err := r.offers(ctx)
			var choice terminal.Choice
			if start := r.start(); err == nil && all[0].engine.Name == start.Engine {
				choice = terminal.Choice{EngineID: start.Engine, ModelID: start.Model, Effort: start.Effort}
			}
			return convert(all, toTerminalEngine), choice, err
		},
		Project: func(context.Context) terminal.Project {
			return terminal.Project{Name: r.opened.Name, Folder: r.opened.Folder}
		},
		WebAddress: func(context.Context) string {
			link, _ := r.window.Link()
			return link
		},
	}
	if browse != nil {
		needs.OpenBrowser = func(_ context.Context, address string) error { return browse(address) }
	}
	return needs
}

// withoutProgress leaves out the progress lines: the terminal window gets them
// from the engines branch through its Progress, also those of the engine list.
func withoutProgress(in <-chan conversation.Event) <-chan conversation.Event {
	out := make(chan conversation.Event)
	go func() {
		defer close(out)
		for e := range in {
			if e.Kind != conversation.Progress {
				out <- e
			}
		}
	}()
	return out
}

// conversationsOfTerminal lists the conversations, or those in which a text
// stands. The places found carry no time, so it is taken from the list.
func (r *root) conversationsOfTerminal(find string) ([]terminal.Conversation, error) {
	all, err := r.conversation.Conversations()
	if err != nil {
		return nil, err
	}
	hit := map[string]bool{}
	if find != "" {
		found, err := r.conversation.Find(find)
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			hit[f.Conversation] = true
		}
	}
	var out []terminal.Conversation
	for _, s := range all {
		if find == "" || hit[s.ID] {
			out = append(out, terminal.Conversation{ID: s.ID, Title: s.Title, At: s.Last})
		}
	}
	return out, nil
}

func toTerminalEngine(o offer) terminal.Engine {
	return terminal.Engine{ID: o.engine.Name, Name: o.engine.Title, Usual: o.models.Usual, Models: convert(o.models.List, func(m engines.Model) terminal.Model {
		return terminal.Model{ID: m.ID, Name: m.Name, UsualEffort: m.UsualEffort,
			Levels: convert(m.Efforts, func(e engines.Effort) terminal.Effort { return terminal.Effort{ID: e.ID, Name: e.Name} })}
	})}
}

var (
	toTerminalKind = map[conversation.EventKind]terminal.EventKind{
		conversation.TextPiece:    terminal.TextPiece,
		conversation.Thinking:     terminal.Thinking,
		conversation.ActivityStep: terminal.Activity,
		conversation.Asked:        terminal.Question,
		conversation.Finished:     terminal.Finished,
		conversation.Failed:       terminal.Failed,
	}
	toTerminalState = map[conversation.ActivityState]terminal.ActivityState{
		conversation.ActivityStarted: terminal.ActivityStarted,
		conversation.ActivityDone:    terminal.ActivityDone,
		conversation.ActivityFailed:  terminal.ActivityFailed,
	}
)

func toTerminalEvent(e conversation.Event) terminal.Event {
	out := terminal.Event{Kind: toTerminalKind[e.Kind], Conversation: e.Conversation, Text: e.Text, On: e.On, Facts: toTerminalFacts(e.Facts)}
	switch e.Kind {
	case conversation.ActivityStep:
		out.Title, out.State = e.Activity.Title, toTerminalState[e.Activity.State]
	case conversation.Asked:
		out.QuestionID, out.Text = e.Question.ID, e.Question.Text
		out.Choices = convert(e.Question.Choices, func(c conversation.Choice) terminal.QuestionChoice {
			return terminal.QuestionChoice{ID: c.ID, Label: c.Label}
		})
	case conversation.Failed:
		if e.Button != nil {
			out.Button = &terminal.Button{Title: e.Button.Title, Does: e.Button.Address}
		}
	}
	return out
}

func toTerminalFacts(f conversation.Facts) terminal.Facts {
	return terminal.Facts{Engine: f.Engine, Model: f.Model, TokensIn: f.TokensIn, TokensOut: f.TokensOut, Took: f.Duration}
}

// toTerminalPast makes the message and the reply of a turn two entries.
func toTerminalPast(t conversation.Turn) []terminal.Past {
	asked := terminal.Past{FromUser: true, At: t.Facts.Sent, Text: t.Text,
		Files: convert(t.Files, func(f conversation.File) terminal.File { return terminal.File{Path: f.Path, Name: f.Name} })}
	if t.State == conversation.TurnRunning {
		return []terminal.Past{asked}
	}
	reply := terminal.Past{At: t.Facts.Sent.Add(t.Facts.Duration), Failure: t.Failure, Stopped: t.State == conversation.TurnStopped}
	if t.State == conversation.TurnFinished {
		reply.Facts = toTerminalFacts(t.Facts)
	}
	var texts []string
	for _, p := range t.Reply {
		if p.Text != "" {
			texts = append(texts, p.Text)
		}
		if p.Activity != nil {
			reply.Activities = append(reply.Activities, terminal.PastActivity{Title: p.Activity.Title, State: toTerminalState[p.Activity.State]})
		}
	}
	reply.Text = strings.Join(texts, "\n\n")
	return []terminal.Past{asked, reply}
}
