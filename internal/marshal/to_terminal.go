package marshal

import (
	"context"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// What the terminal window needs, answered by the conversation, the engines and
// the project branch.

// place is where the next message of the terminal window goes. The window does
// not say it with the message, so it is remembered here.
type place struct {
	mu           sync.Mutex
	conversation string // empty begins a new one
	choice       terminal.Choice
}

func (p *place) get() (string, terminal.Choice) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.conversation, p.choice
}

func (p *place) goTo(conversation string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.conversation = conversation
}

func (p *place) choose(c terminal.Choice) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.choice = c
}

// needsOfTerminal is called once for the window. browse opens a page in the
// browser; when it is nil the window shows the address.
func (r *root) needsOfTerminal(browse func(address string) error) terminal.Needs {
	at := &place{}
	needs := terminal.Needs{
		Send: func(ctx context.Context, m terminal.Message) <-chan terminal.Event {
			id, choice := at.get()
			return relay(r.take(ctx, conversation.Message{
				Conversation: id, Text: m.Text,
				Files:  convert(m.Files, func(f terminal.File) conversation.File { return conversation.File{Path: f.Path, Name: f.Name} }),
				Engine: choice.EngineID, Model: choice.ModelID, Effort: choice.Effort,
			}), func(e conversation.Event) terminal.Event {
				at.goTo(e.Conversation) // a new conversation gets its id with the first event
				return toTerminalEvent(e)
			})
		},
		Answer: func(_ context.Context, question, choice string) error {
			id, _ := at.get()
			return r.conversation.Answer(id, question, choice)
		},
		Conversations: func(_ context.Context, find string) ([]terminal.Conversation, error) {
			return r.conversationsOfTerminal(find)
		},
		OpenConversation: func(_ context.Context, id string) ([]terminal.Past, error) {
			c, err := r.conversation.Open(id)
			if err != nil {
				return nil, err
			}
			at.goTo(id)
			var past []terminal.Past
			for _, t := range c.Turns {
				past = append(past, toTerminalPast(t)...)
			}
			return past, nil
		},
		NewConversation: func(context.Context) error {
			at.goTo("")
			return nil
		},
		Engines: func(ctx context.Context) ([]terminal.Engine, terminal.Choice, error) {
			all, err := r.offers(ctx)
			if err != nil {
				return nil, terminal.Choice{}, err
			}
			if _, choice := at.get(); choice.EngineID == "" {
				at.choose(terminal.Choice{EngineID: all[0].engine.Name})
			}
			_, choice := at.get()
			return convert(all, toTerminalEngine), choice, nil
		},
		Choose: func(_ context.Context, c terminal.Choice) error {
			at.choose(c)
			return nil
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
		needs.OpenBrowser = func(context.Context, string) error {
			link, err := r.window.Link() // the address the window holds may be too old by now
			if err != nil {
				return err
			}
			return browse(link)
		}
	}
	return needs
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

// toTerminalEngine gives the efforts by their ids, since the window hands back
// what it shows.
func toTerminalEngine(o offer) terminal.Engine {
	return terminal.Engine{ID: o.engine.Name, Name: o.engine.Title, Models: convert(o.models.List, func(m engines.Model) terminal.Model {
		return terminal.Model{ID: m.ID, Name: m.Name, Efforts: convert(m.Efforts, func(e engines.Effort) string { return e.ID })}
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
	out := terminal.Event{Kind: toTerminalKind[e.Kind], Text: e.Text, On: e.On, Facts: toTerminalFacts(e.Facts)}
	switch e.Kind {
	case conversation.ActivityStep:
		out.Title, out.State = e.Activity.Title, toTerminalState[e.Activity.State]
	case conversation.Asked:
		out.QuestionID, out.Text = e.Question.ID, e.Question.Text
		out.Choices = convert(e.Question.Choices, func(c conversation.Choice) terminal.QuestionChoice {
			return terminal.QuestionChoice{ID: c.ID, Label: c.Label}
		})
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
	reply := terminal.Past{At: t.Facts.Sent.Add(t.Facts.Duration), Failure: t.Failure}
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
