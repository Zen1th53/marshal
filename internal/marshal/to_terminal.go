package marshal

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// What the terminal window needs, and its conversation, answered by the
// conversation, the engines and the project branch. Its pages are in
// to_terminal_*.go.

// needsOfTerminal is called once for the window. browse opens a page in the
// browser; when it is nil the window shows the address.
func (r *root) needsOfTerminal(browse func(address string) error) terminal.Needs {
	needs := terminal.Needs{
		Send: func(ctx context.Context, m terminal.Message) <-chan terminal.Event {
			return relay(r.take(ctx, fromTerminalMessage(m)), toTerminalEvent)
		},
		ProgressInReply: true,
		Follow: func(ctx context.Context, id string) (<-chan terminal.Event, bool) {
			events, runs := r.conversation.Follow(ctx, id)
			if !runs {
				return nil, false
			}
			return relayUntil(ctx, events, toTerminalEvent), true
		},
		StopReply: func(_ context.Context, id string) error {
			r.conversation.Stop(id)
			return nil
		},
		AnswerIn: func(_ context.Context, conversation, question, choice string) error {
			return r.conversation.Answer(conversation, question, choice)
		},
		AnswerWith: func(_ context.Context, conversation, question, choice, words string) error {
			return r.conversation.AnswerWith(conversation, question, choice, words)
		},
		Queue: terminal.Queue{
			Add: func(_ context.Context, m terminal.Message) error { return r.queue(fromTerminalMessage(m)) },
			List: func(_ context.Context, id string) ([]terminal.Queued, error) {
				all, err := r.waitingIn(id)
				return convert(all, func(w conversation.Waiting) terminal.Queued {
					return terminal.Queued{ID: w.ID, Text: w.Text, Files: convert(w.Files, toTerminalFile), Held: w.Held}
				}), err
			},
			Change: func(_ context.Context, conversation, id, text string) error {
				return r.conversation.EditWaiting(conversation, id, text)
			},
			Move: func(_ context.Context, conversation, id, before string) error {
				return r.conversation.MoveWaiting(conversation, id, before)
			},
			Remove: func(_ context.Context, conversation, id string) error {
				return r.conversation.RemoveWaiting(conversation, id)
			},
			SendNow: func(_ context.Context, conversation, id string) error {
				return r.conversation.SendNow(conversation, id)
			},
		},
		RenameConversation: func(_ context.Context, id, title string) error { return r.rename(id, title) },
		DeleteConversation: func(_ context.Context, id string) error { return r.delete(id) },
		PinConversation:    func(_ context.Context, id string, on bool) error { return r.pin(id, on) },
		EngineFunctions: func(_ context.Context, engine string) ([]terminal.EngineFunction, error) {
			return convert(r.functionsOf(engine), func(f engines.Function) terminal.EngineFunction {
				return terminal.EngineFunction{Name: f.Name, About: f.About, Text: f.Text, More: f.Asks != ""}
			}), nil
		},
		News: func(ctx context.Context) <-chan terminal.News {
			return relayUntil(ctx, r.conversation.Watch(ctx), func(n conversation.News) terminal.News {
				return terminal.News{Conversation: n.Conversation, Kind: toTerminalNews[n.Kind]}
			})
		},
		Notices:      r.notices,
		Limits:       func(ctx context.Context) string { return limitWords(r.engines.Limits(ctx)) },
		LimitList:    r.limitsOfTerminal,
		EngineStates: r.engineStates,
		SignIn:       r.signInOfTerminal,
		Computer: func(ctx context.Context) ([]terminal.Reading, error) {
			now, err := r.computer.now(ctx)
			return toTerminalReadings(now), err
		},
		Journal: r.journalOfTerminal,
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
			turns, err := r.turns(id)
			var past []terminal.Past
			for _, t := range turns {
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
			return convert(all, r.toTerminalEngine), choice, err
		},
		Project: func(context.Context) terminal.Project {
			return terminal.Project{Name: r.opened.Name, Folder: r.opened.Folder}
		},
		WebAddress: func(context.Context) string {
			link, _ := r.window.Link()
			return link
		},
		Settings: r.settingsOfTerminal(),
		Work:     r.workOfTerminal(),
		Memory:   r.memoryOfTerminal(),
		Install:  r.installOfTerminal(),
	}
	if browse != nil {
		needs.OpenBrowser = func(_ context.Context, address string) error { return browse(address) }
	}
	return needs
}

func fromTerminalMessage(m terminal.Message) conversation.Message {
	return conversation.Message{
		Conversation: m.Conversation, Text: m.Text,
		Files:  convert(m.Files, func(f terminal.File) conversation.File { return conversation.File{Path: f.Path, Name: f.Name} }),
		Engine: m.Engine, Model: m.Model, Effort: m.Effort, PermissionMode: m.Permission,
	}
}

func toTerminalFile(f conversation.File) terminal.File {
	return terminal.File{Path: f.Path, Name: f.Name}
}

// conversationsOfTerminal lists the conversations, or those in which a text
// stands; one that was found in several places comes once.
func (r *root) conversationsOfTerminal(find string) ([]terminal.Conversation, error) {
	row := func(id, title string, last time.Time) terminal.Conversation {
		return terminal.Conversation{ID: id, Title: title, At: last, Note: earlierNote(id), ReadOnly: isEarlier(id)}
	}
	all, err := r.conversations()
	if find == "" {
		return convert(all, func(s conversation.Summary) terminal.Conversation {
			one := row(s.ID, s.Title, s.Last)
			one.Pinned = s.Pinned
			return one
		}), err
	}
	found, err := r.find(find)
	pinned := map[string]bool{}
	for _, s := range all {
		pinned[s.ID] = s.Pinned
	}
	var out []terminal.Conversation
	seen := map[string]bool{}
	for _, f := range found {
		if !seen[f.Conversation] {
			seen[f.Conversation] = true
			one := row(f.Conversation, f.Title, f.Last)
			one.Pinned = pinned[f.Conversation]
			out = append(out, one)
		}
	}
	return out, err
}

// limitWords says what is left of each limit: "Codex 5h limit 58% left". The page has
// also those that are for single models only.
func limitWords(all []engines.Limit) string {
	all = slices.DeleteFunc(slices.Clone(all), func(l engines.Limit) bool { return l.Pool != "" })
	return strings.Join(convert(all, func(l engines.Limit) string {
		return fmt.Sprintf("%s %s %.0f%% left", l.Title, l.Name, max(100-l.Used, 0))
	}), " · ")
}

func (r *root) toTerminalEngine(o offer) terminal.Engine {
	usual, err := r.startMode(o.engine.Name)
	if usual == "" && err == nil { // with an error it is not known, and a message then says so
		usual = o.engine.Modes.Usual
	}
	out := terminal.Engine{ID: o.engine.Name, Name: o.engine.Title, Usual: o.models.Usual, UsualPermission: usual, WorkPermission: o.engine.Modes.Usual} // work begins without a mode
	out.Permissions = convert(o.engine.Modes.List, func(m engines.Mode) terminal.Permission { return terminal.Permission(m) })
	out.Models = convert(o.models.List, func(m engines.Model) terminal.Model {
		return terminal.Model{ID: m.ID, Name: m.Name, UsualEffort: m.UsualEffort,
			Levels: convert(m.Efforts, func(e engines.Effort) terminal.Effort { return terminal.Effort{ID: e.ID, Name: e.Name} })}
	})
	return out
}

var (
	toTerminalKind = map[conversation.EventKind]terminal.EventKind{
		conversation.TextPiece:     terminal.TextPiece,
		conversation.Thinking:      terminal.Thinking,
		conversation.ActivityStep:  terminal.Activity,
		conversation.Asked:         terminal.Question,
		conversation.Answered:      terminal.Answered,
		conversation.ContextFilled: terminal.Context,
		conversation.Note:          terminal.Note,
		conversation.Progress:      terminal.Progress,
		conversation.Finished:      terminal.Finished,
		conversation.Failed:        terminal.Failed,
		conversation.ModeChanged:   terminal.PermissionChanged,
		conversation.AddedToTurn:   terminal.AddedMessage,
	}
	toTerminalNews = map[conversation.NewsKind]terminal.NewsKind{
		conversation.NewsStarted:  terminal.ReplyBegan,
		conversation.NewsAsked:    terminal.ReplyAsks,
		conversation.NewsAnswered: terminal.ReplyGoesOn,
		conversation.NewsEnded:    terminal.ReplyEnded,
		conversation.NewsWaiting:  terminal.QueueChanged,
	}
	toTerminalState = map[conversation.ActivityState]terminal.ActivityState{
		conversation.ActivityStarted: terminal.ActivityStarted,
		conversation.ActivityDone:    terminal.ActivityDone,
		conversation.ActivityFailed:  terminal.ActivityFailed,
	}
)

func toTerminalEvent(e conversation.Event) terminal.Event {
	out := terminal.Event{Kind: toTerminalKind[e.Kind], Conversation: e.Conversation, Text: e.Text, On: e.On, Permission: e.PermissionMode,
		Facts: toTerminalFacts(e.Facts), Stopped: e.Stopped, Used: e.Context.Used, Size: e.Context.Size, Button: toTerminalButton(e.Button)}
	switch e.Kind {
	case conversation.ActivityStep:
		out.Title, out.State, out.Output = e.Activity.Title, toTerminalState[e.Activity.State], e.Activity.Output
	case conversation.AddedToTurn:
		if e.Added != nil {
			out.Text, out.Files = e.Added.Text, convert(e.Added.Files, toTerminalFile)
		}
	case conversation.Asked:
		out.Text = e.Question.Text
		out.Choices = convert(e.Question.Choices, func(c conversation.Choice) terminal.QuestionChoice {
			return terminal.QuestionChoice(c)
		})
		fallthrough
	case conversation.Answered:
		out.QuestionID, out.Answer = e.Question.ID, e.Question.Answer
	}
	return out
}

func toTerminalButton(b *conversation.Button) *terminal.Button {
	if b == nil {
		return nil
	}
	return &terminal.Button{Title: b.Title, Does: b.Address}
}

func toTerminalFacts(f conversation.Facts) terminal.Facts {
	return terminal.Facts{Engine: f.Engine, Model: f.Model, TokensIn: f.TokensIn, TokensOut: f.TokensOut, Took: f.Duration}
}

// toTerminalPast makes the message and the reply of a turn two entries.
func toTerminalPast(t conversation.Turn) []terminal.Past {
	running := t.State == conversation.TurnRunning
	asked := terminal.Past{FromUser: true, At: t.Facts.Sent, Text: t.Text, Running: running,
		Files:  convert(t.Files, toTerminalFile),
		Choice: terminal.Choice{EngineID: t.Engine, ModelID: t.Model, Effort: t.Effort, Permission: t.PermissionMode}}
	if running {
		return []terminal.Past{asked}
	}
	reply := terminal.Past{At: t.Facts.Sent.Add(t.Facts.Duration), Failure: t.Failure, Button: toTerminalButton(t.Button),
		Notes: t.Notes, Stopped: t.State == conversation.TurnStopped, Pieces: convert(t.Reply, toTerminalPiece)}
	if t.State != conversation.TurnFailed {
		reply.Facts = toTerminalFacts(t.Facts)
	}
	return []terminal.Past{asked, reply}
}

func toTerminalPiece(p conversation.Part) terminal.PastPiece {
	out := terminal.PastPiece{Text: p.Text}
	if p.Activity != nil {
		out.Activity = &terminal.PastActivity{Title: p.Activity.Title, State: toTerminalState[p.Activity.State], Output: p.Activity.Output}
	}
	if p.Added != nil {
		out.Added = &terminal.Message{Text: p.Added.Text, Files: convert(p.Added.Files, toTerminalFile)}
	}
	if p.Question != nil {
		out.Question = &terminal.PastQuestion{Text: p.Question.Text}
		for _, c := range p.Question.Choices {
			if c.ID == p.Question.Answer {
				out.Question.Answer, out.Question.No = c.Label, c.No
			}
		}
	}
	return out
}
