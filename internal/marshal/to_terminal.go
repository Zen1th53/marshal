package marshal

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the terminal window needs, and its conversation, answered by the
// conversation, the engines and the project branch. Its pages are in
// to_terminal_*.go.

// needsOfTerminal is called once for the window. browse opens a page in the
// browser; when it is nil the window shows the address.
func (r *root) needsOfTerminal(browse func(address string) error) terminal.Needs {
	needs := terminal.Needs{
		Send: func(ctx context.Context, m terminal.Message) <-chan terminal.Event {
			said := fromTerminalMessage(m)
			if m.ChangePlan || m.PlanTree {
				r.expectPlan(m.Conversation, m.Text)
			}
			return telling(&r.moved, relay(r.eachEnd(context.Background(), r.take(ctx, said), asksBoth(said)), r.withPlan(toTerminalEvent)))
		},
		GetReady: func(_ context.Context, n terminal.Next) {
			r.getReady(fromTerminalMessage(terminal.Message{Conversation: n.Conversation, Second: n.Second,
				Engine: n.Lead.EngineID, Model: n.Lead.ModelID, Effort: n.Lead.Effort, Permission: n.Lead.Permission}))
		},
		Follow: func(ctx context.Context, id string) (<-chan terminal.Event, bool) {
			events, runs := r.conversation.Follow(ctx, id)
			if !runs {
				return nil, false
			}
			return relayUntil(ctx, r.eachEnd(ctx, events, false), r.withPlan(toTerminalEvent)), true
		},
		StopReply: func(_ context.Context, id, turn string) error { return r.stopReply(id, turn, "") },
		AnswerIn: func(_ context.Context, conversation, question, choice string) error {
			return r.conversation.Answer(conversation, question, choice)
		},
		AnswerWith: func(_ context.Context, conversation, question, choice, words string) error {
			return r.conversation.AnswerWith(conversation, question, choice, words)
		},
		Queue: terminal.Queue{
			Add: func(_ context.Context, m terminal.Message) error {
				if m.ChangePlan || m.PlanTree {
					r.expectPlan(m.Conversation, m.Text)
				}
				return r.queue(fromTerminalMessage(m))
			},
			List: func(_ context.Context, id string) ([]terminal.Queued, error) {
				all, err := r.waitingIn(id)
				return convert(all, func(w conversation.Waiting) terminal.Queued {
					return terminal.Queued{ID: w.ID, Text: w.Text, Files: convert(w.Files, toTerminalFile), Held: w.Held}
				}), err
			},
			Change: func(_ context.Context, conversation, id, original, text string) error {
				return r.editWaiting(conversation, id, original, text)
			},
			Move: func(_ context.Context, conversation, id, before string) error {
				return r.conversation.MoveWaiting(conversation, id, before)
			},
			Remove: func(_ context.Context, conversation, id string) error {
				return r.conversation.RemoveWaiting(conversation, id)
			},
			SendNow: func(_ context.Context, conversation, id string) error {
				return r.sendNow(conversation, id)
			},
			GoOn: func(_ context.Context, conversation string) error { return r.goOn(conversation) },
		},
		Two: terminal.Two{
			Choose: func(_ context.Context, id string, lead, second terminal.Choice) error {
				if second.EngineID == "" {
					return r.keepVoices(id, fromTerminalVoice(lead), nil)
				}
				other := fromTerminalVoice(second)
				return r.keepVoices(id, fromTerminalVoice(lead), &other)
			},
			Stop: func(_ context.Context, id, turn string, second bool) error {
				if second {
					return r.stopReply(id, turn, conversation.SeatSecond)
				}
				return r.stopReply(id, turn, conversation.SeatLead)
			},
			Next: func(context.Context) terminal.Choice {
				m, _ := r.next.now(r.start())
				return toTerminalSecond(m.Second)
			},
		},
		SendAgain: func(_ context.Context, conversation, turn string) error {
			return r.sendAgain(conversation, turn)
		},
		CutOffs: func(context.Context) ([]terminal.CutReply, error) {
			all, err := r.conversation.CutOffs()
			return convert(all, func(c conversation.CutOff) terminal.CutReply {
				return terminal.CutReply{Conversation: c.Conversation, Title: c.Title, Lead: c.Who != conversation.SeatSecond, Second: c.Who == conversation.SeatSecond}
			}), err
		},
		Leave: func(_ context.Context, conversation, turn string) error {
			return r.conversation.Leave(conversation, turn)
		},
		CopyConversation: func(_ context.Context, id, before string) (terminal.Copied, error) {
			c, err := r.copyConversation(id, before)
			return terminal.Copied{ID: c.ID, Text: c.Text, Files: convert(c.Files, toTerminalFile), GoesOn: r.toTerminalChoice(c.GoesOn)}, err
		},
		RenameConversation: func(_ context.Context, id, title string) error { return r.rename(id, title) },
		DeleteConversation: func(_ context.Context, id string) error { return r.delete(id) },
		PinConversation:    func(_ context.Context, id string, on bool) error { return r.pin(id, on) },
		EngineFunctions: func(_ context.Context, engine string) ([]terminal.EngineFunction, error) {
			return convert(r.functionsOf(engine), func(f engines.Function) terminal.EngineFunction {
				return terminal.EngineFunction{Name: f.Name, About: f.About, Text: f.Text, More: f.Asks != ""}
			}), nil
		},
		Changed: r.changed,
		News: func(ctx context.Context) <-chan terminal.News {
			r.begun.window.Store(&ctx) // the window follows them as long as it is there
			return relayUntil(ctx, r.conversation.Watch(ctx), func(n conversation.News) terminal.News {
				out := terminal.News{Conversation: n.Conversation, Kind: toTerminalNews[n.Kind], Permission: n.PermissionMode}
				if n.Kind == conversation.NewsVoices {
					now, known := r.goesOn(n.Conversation)
					if !known {
						return terminal.News{}
					}
					out.Lead, out.Second = r.toTerminalChoice(now), toTerminalSecond(now.Second)
				}
				return out
			})
		},
		Says: func(ctx context.Context) <-chan terminal.Said {
			return some(ctx, r.told(ctx), func(n notice) (terminal.Said, bool) { // a memory that waits has a card of its own there
				return terminal.Said{ID: n.id, Text: n.text, More: strings.Join(n.lines, "\n"), Opens: toTerminalPlace[n.leads], Which: n.branch, Gone: n.text == "", Forgotten: n.forgets}, !n.away
			})
		},
		Busy:         r.atWork,
		Removing:     r.gate.closed,
		PutAway:      func(_ context.Context, id string) { r.putAway(id, true) },
		Limits:       func(ctx context.Context) string { return limitWords(r.limitsNow(ctx)) },
		LimitList:    r.limitsOfTerminal,
		EngineStates: r.engineStates,
		LookAtEngine: func(ctx context.Context, id string) (terminal.EngineState, error) {
			defer r.moved.tell()
			s, there := r.install.LookAtEngine(ctx, id)
			if !there {
				return terminal.EngineState{}, errors.New("There is no such engine.")
			}
			return r.toTerminalState(s), nil
		},
		SignIn: func(ctx context.Context, engine string) <-chan terminal.StepLine {
			return r.signInOfTerminal(ctx, engine, r.accounts()[engine])
		},
		SignInAt: func(ctx context.Context, at terminal.SignInPlace) <-chan terminal.StepLine {
			return r.signInOfTerminal(ctx, at.Engine, at.Account)
		},
		Elsewhere: func(ctx context.Context) ([]terminal.Talk, []string, error) {
			all, notes := r.elsewhere(ctx)
			return convert(all, func(c project.EngineConversation) terminal.Talk {
				return terminal.Talk{ID: earlierMark + c.ID, Title: c.Title, Engine: c.Engine, At: c.Time}
			}), notes, nil
		},
		Copies: r.copiesOfTerminal(),
		Computer: func(ctx context.Context) ([]terminal.Reading, error) {
			now, err := r.computer.now(ctx)
			others, err2 := r.opened.Running()
			figures, err3 := r.opened.Figures()
			return slices.Concat(toTerminalReadings(now), othersOfTerminal(others), convert(figures, toTerminalFigure)), cmp.Or(err, err2, err3)
		},
		Journal:    r.journalOfTerminal,
		StatusItem: r.statusItem,
		Press: func(_ context.Context, b terminal.Button) string {
			if browse == nil || browse(b.Does) != nil {
				return "The page is at " + b.Does
			}
			return ""
		},
		Conversations: func(ctx context.Context, find string) ([]terminal.Conversation, error) {
			return r.conversationsOfTerminal(ctx, find)
		},
		OpenConversation: func(_ context.Context, id string) ([]terminal.Past, error) {
			turns, err := r.turns(id)
			var past []terminal.Past
			for _, t := range turns {
				past = append(past, r.toTerminalPast(t)...)
				past[len(past)-1].After = t.After
			}
			// The last message says what the next one goes to, also when that was chosen since.
			for i := len(past) - 1; i >= 0; i-- {
				if p := &past[i]; p.FromUser {
					if now, known := r.goesOn(id); known {
						if p.Running {
							p.Asked, p.AskedSecond = p.Choice, p.Second
						}
						p.Choice, p.Second = r.toTerminalChoice(now), toTerminalSecond(now.Second)
					}
					break
				}
			}
			return past, err
		},
		Engines: func(ctx context.Context) ([]terminal.Engine, terminal.Choice, error) {
			all, coming, err := r.offersSoon(ctx)
			var choice terminal.Choice
			if start := r.lead(); err == nil && slices.ContainsFunc(all, func(o offer) bool { return o.engine.Name == start.Engine }) {
				choice = terminal.Choice{EngineID: start.Engine, ModelID: start.Model, Effort: start.Effort}
			}
			return convert(all, func(o offer) terminal.Engine {
				e := r.toTerminalEngine(o)
				e.Coming = coming && !o.models.Read // the window asks again while one has it
				return e
			}), choice, err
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
		Tree:     r.treeOfTerminal(),
		Memory:   r.memoryOfTerminal(),
		Install:  r.installOfTerminal(),
	}
	if browse != nil {
		needs.OpenBrowser = func(_ context.Context, address string) error { return browse(address) }
	}
	return needs
}

func fromTerminalMessage(m terminal.Message) conversation.Message {
	second := fromTerminalVoice(m.Second) // without an engine it says that only one model answers
	return conversation.Message{
		Conversation: m.Conversation, Text: m.Text, Second: &second, Who: fromTerminalWho[m.To],
		Files:  convert(m.Files, func(f terminal.File) conversation.File { return conversation.File{Path: f.Path, Name: f.Name} }),
		Engine: m.Engine, Model: m.Model, Effort: m.Effort, PermissionMode: m.Permission, Discuss: m.Discuss,
	}
}

var (
	toTerminalWho   = map[conversation.Seat]terminal.Who{"": terminal.Both, conversation.SeatLead: terminal.OnlyLead, conversation.SeatSecond: terminal.OnlySecond}
	fromTerminalWho = map[terminal.Who]conversation.Seat{terminal.Both: "", terminal.OnlyLead: conversation.SeatLead, terminal.OnlySecond: conversation.SeatSecond}
)

func fromTerminalVoice(c terminal.Choice) conversation.Voice {
	return conversation.Voice{Engine: c.EngineID, Model: c.ModelID, Effort: c.Effort, PermissionMode: c.Permission}
}

// toTerminalSecond leaves the permission mode out: the second always only reads and plans.
func toTerminalSecond(v *conversation.Voice) terminal.Choice {
	if v == nil {
		return terminal.Choice{}
	}
	return terminal.Choice{EngineID: v.Engine, ModelID: v.Model, Effort: v.Effort}
}

func toTerminalFile(f conversation.File) terminal.File {
	return terminal.File{Path: f.Path, Name: f.Name}
}

// conversationsOfTerminal lists the conversations, or those in which a text
// stands; one that was found in several places comes once.
func (r *root) conversationsOfTerminal(ctx context.Context, find string) ([]terminal.Conversation, error) {
	row := func(id, title string, last time.Time) terminal.Conversation {
		return terminal.Conversation{ID: id, Title: title, At: last, Note: earlierNote(id), ReadOnly: isEarlier(id)}
	}
	if find == "" {
		all, err := r.conversations()
		return convert(all, func(s conversation.Summary) terminal.Conversation {
			one := row(s.ID, s.Title, s.Last)
			one.Pinned = s.Pinned
			return one
		}), err
	}
	found, err := r.find(ctx, find)
	var out []terminal.Conversation
	seen := map[string]bool{}
	for _, f := range found {
		if !seen[f.Conversation] {
			seen[f.Conversation] = true
			one := row(f.Conversation, f.Title, f.Last)
			one.Pinned = f.Pinned
			out = append(out, one)
		}
	}
	return out, err
}

// limitWords says what is left of each limit: "Codex 5h limit 58% left".
func limitWords(all []engines.Limit) string {
	return strings.Join(convert(all, func(l engines.Limit) string {
		return fmt.Sprintf("%s %s %.0f%% left", l.Title, l.Name, max(100-l.Used, 0))
	}), " · ")
}

func (r *root) toTerminalEngine(o offer) terminal.Engine {
	usual, err := r.startMode(o.engine.Name)
	if usual == "" && err == nil { // with an error it is not known, and a message then says so
		usual = o.engine.Modes.Usual
	}
	out := terminal.Engine{ID: o.engine.Name, Name: o.engine.Title, Usual: o.models.Usual, UsualPermission: usual, WorkPermission: usual}
	out.Permissions = convert(o.engine.Modes.List, func(m engines.Mode) terminal.Permission { return terminal.Permission(m) })
	out.Models = convert(o.models.List, func(m engines.Model) terminal.Model {
		return terminal.Model{ID: m.ID, Name: m.Name, Stands: m.Runs, UsualEffort: m.UsualEffort,
			Levels: convert(m.Efforts, func(e engines.Effort) terminal.Effort { return terminal.Effort{ID: e.ID, Name: e.Name} })}
	})
	advising := r.advising(o.engine.Name)
	out.AsSecond, out.NotSecond = advising.Text, !advising.Possible
	return out
}

var (
	toTerminalKind = map[conversation.EventKind]terminal.EventKind{
		conversation.TextPiece:     terminal.TextPiece,
		conversation.Thinking:      terminal.Thinking,
		conversation.ActivityStep:  terminal.Activity,
		conversation.Asked:         terminal.Question,
		conversation.Answered:      terminal.Answered,
		conversation.Withdrawn:     terminal.Question,
		conversation.ContextFilled: terminal.Context,
		conversation.Note:          terminal.Note,
		conversation.Progress:      terminal.Progress,
		conversation.Finished:      terminal.Finished,
		conversation.Failed:        terminal.Failed,
		conversation.ModeChanged:   terminal.PermissionChanged,
		conversation.AddedToTurn:   terminal.AddedMessage,
		conversation.StepsTold:     terminal.ToDo,
		conversation.TriesAgain:    terminal.Retry,
		conversation.CommandQuiet:  terminal.Quiet,
		conversation.WrittenAnew:   terminal.WrittenAnew,
		conversation.Exchanged:     terminal.Exchanged,
	}
	toTerminalPlace = map[leads]terminal.SaidPage{toSettings: terminal.SaidSettings, toBranches: terminal.SaidBranch}
	toTerminalNews  = map[conversation.NewsKind]terminal.NewsKind{
		conversation.NewsStarted:   terminal.ReplyBegan,
		conversation.NewsAsked:     terminal.ReplyAsks,
		conversation.NewsAnswered:  terminal.ReplyGoesOn,
		conversation.NewsWithdrawn: terminal.ReplyGoesOn,
		conversation.NewsEnded:     terminal.ReplyEnded,
		conversation.NewsWaiting:   terminal.QueueChanged,
		conversation.NewsMode:      terminal.PermissionMoved,
		conversation.NewsVoices:    terminal.PairChanged,
		conversation.NewsRemarked:  terminal.Remarked,
		conversation.NewsSettled:   terminal.Settled,
	}
	toTerminalState = map[conversation.ActivityState]terminal.ActivityState{
		conversation.ActivityStarted: terminal.ActivityStarted,
		conversation.ActivityDone:    terminal.ActivityDone,
		conversation.ActivityFailed:  terminal.ActivityFailed,
	}
)

func toTerminalEvent(e conversation.Event) terminal.Event {
	out := terminal.Event{Kind: toTerminalKind[e.Kind], Conversation: e.Conversation, Turn: e.Turn, Text: e.Text, On: e.On, Permission: e.PermissionMode,
		Facts: toTerminalFacts(e.Facts), Stopped: e.Stopped, EndedByMarshal: e.EndedByMarshal, Used: e.Context.Used, Size: e.Context.Size, Button: toTerminalButton(e.Button),
		SignIn: (*terminal.SignInPlace)(e.SignIn), Second: e.Voice == conversation.SeatSecond, Limited: e.Limited, Held: e.Held}
	switch e.Kind {
	case conversation.ActivityStep:
		out.StepID, out.Title, out.State, out.Output = e.Activity.ID, e.Activity.Title, toTerminalActivity(e.Activity), e.Activity.Output
		out.Took, out.Change = e.Activity.Took, e.Activity.Change
	case conversation.Exchanged:
		if e.Exchange != nil {
			out.Exchange = toTerminalExchange(*e.Exchange)
		}
	case conversation.StepsTold:
		out.Steps = convert(e.Steps, toTerminalStep)
	case conversation.CommandQuiet:
		out.Title, out.Took = e.Quiet.Title, e.Quiet.For
	case conversation.AddedToTurn:
		if e.Added != nil {
			out.Text, out.Files = e.Added.Text, convert(e.Added.Files, toTerminalFile)
		}
	case conversation.Withdrawn:
		out.QuestionID, out.Withdrawn = e.Question.ID, true
	case conversation.Asked:
		out.Text, out.Plan, out.Reason = e.Question.Text, e.Question.Plan, e.Question.Reason
		out.At = e.Question.At
		out.Choices = convert(e.Question.Choices, func(c conversation.Choice) terminal.QuestionChoice {
			return terminal.QuestionChoice(c)
		})
		fallthrough
	case conversation.Answered:
		out.QuestionID, out.Answer, out.Words = e.Question.ID, e.Question.Answer, e.Question.Words
	}
	return out
}

func (r *root) toTerminalChoice(s conversation.Settings) terminal.Choice {
	return terminal.Choice{EngineID: s.Engine, ModelID: s.Model, Effort: s.Effort, Permission: r.modeIn(s.Engine, s.PermissionMode, s.ModeUnknown)}
}

func toTerminalStep(s conversation.Step) terminal.ToDoStep {
	return terminal.ToDoStep{Text: s.Text, State: toTerminalState[s.State]} // one that waits has none
}

func toTerminalButton(b *conversation.Button) *terminal.Button {
	if b == nil {
		return nil
	}
	return &terminal.Button{Title: b.Title, Does: b.Address}
}

func toTerminalFacts(f conversation.Facts) terminal.Facts {
	return terminal.Facts{Engine: f.Engine, Model: f.Model, TokensIn: f.TokensIn, TokensOut: f.TokensOut, Took: cmp.Or(f.Worked, f.Duration)}
}

// toTerminalPast makes an entry of the message of a turn and one of each reply to it.
func (r *root) toTerminalPast(t conversation.Turn) []terminal.Past {
	running := t.State == conversation.TurnRunning
	asked := terminal.Past{FromUser: true, Withheld: t.Withheld, Turn: t.ID, At: t.Facts.Sent, Text: t.Text, Running: running,
		Files:  convert(t.Files, toTerminalFile),
		Choice: terminal.Choice{EngineID: t.Engine, ModelID: t.Model, Effort: t.Effort, Permission: r.modeIn(t.Engine, t.PermissionMode, t.ModeUnknown)},
		Second: toTerminalSecond(t.Second), To: toTerminalWho[t.Who]}
	if running {
		return []terminal.Past{asked}
	}
	reply := terminal.Past{Turn: t.ID, CutOff: t.CutOff, At: t.Facts.Sent.Add(t.Facts.Duration), Failure: t.Failure, Button: toTerminalButton(t.Button), SignIn: (*terminal.SignInPlace)(t.SignIn),
		Notes: t.Notes, Held: t.Held, Limited: t.Limited, Answered: t.Facts.Model, Stopped: t.State == conversation.TurnStopped, EndedByMarshal: t.EndedByMarshal, Pieces: convert(t.Reply, toTerminalPiece), Steps: convert(t.Steps, toTerminalStep)}
	if t.State != conversation.TurnFailed {
		reply.Facts = toTerminalFacts(t.Facts)
	}
	if t.Second == nil {
		return []terminal.Past{asked, reply}
	}
	past := []terminal.Past{asked}
	if t.Who != conversation.SeatSecond {
		reply.By = terminal.Choice{EngineID: t.Engine, ModelID: t.Model, Effort: t.Effort}
		past = append(past, reply)
	}
	if s := t.SecondReply; s != nil {
		second := terminal.Past{Turn: t.ID, By: toTerminalSecond(t.Second), BySecond: true, CutOff: s.CutOff, At: s.Facts.Sent.Add(s.Facts.Duration),
			Failure: s.Failure, Held: s.Held, Limited: s.Limited, Answered: s.Facts.Model, Button: toTerminalButton(s.Button), SignIn: (*terminal.SignInPlace)(s.SignIn), Notes: s.Notes, Stopped: s.State == conversation.TurnStopped,
			EndedByMarshal: s.EndedByMarshal, Pieces: convert(s.Reply, toTerminalPiece), Steps: convert(s.Steps, toTerminalStep)}
		if s.State != conversation.TurnFailed {
			second.Facts = toTerminalFacts(s.Facts)
		}
		past = append(past, second)
	}
	return past
}

// toTerminalActivity tells a step that was refused from one that went wrong.
func toTerminalActivity(a conversation.Activity) terminal.ActivityState {
	if a.Declined {
		return terminal.ActivityRefused
	}
	return toTerminalState[a.State]
}

func toTerminalExchange(x conversation.Exchange) terminal.Exchange {
	return terminal.Exchange{Number: x.Number, Kind: terminal.ExchangeKind(x.Kind), Result: terminal.ExchangeResult(x.Result),
		CutShort: x.CutShort, Why: x.Why, Refused: x.Refused}
}

func toTerminalPiece(p conversation.Part) terminal.PastPiece {
	out := terminal.PastPiece{Text: p.Text, Thought: p.Thought}
	if p.Exchange != nil {
		x := toTerminalExchange(*p.Exchange)
		out.Exchange = &x
	}
	if p.Activity != nil {
		out.Activity = &terminal.PastActivity{Title: p.Activity.Title, State: toTerminalActivity(*p.Activity), Output: p.Activity.Output, Change: p.Activity.Change, Took: p.Activity.Took}
	}
	if p.Added != nil {
		out.Added = &terminal.Message{Text: p.Added.Text, Files: convert(p.Added.Files, toTerminalFile)}
	}
	if p.Question != nil {
		out.Question = &terminal.PastQuestion{Text: p.Question.Text, Plan: p.Question.Plan, Reason: p.Question.Reason, Words: p.Question.Words}
		for _, c := range p.Question.Choices {
			if c.ID == p.Question.Answer {
				out.Question.Answer, out.Question.No = c.Label, c.No
			}
		}
	}
	return out
}

// statusItem is the text of an item of the status line that the terminal does not know
// itself.
func (r *root) statusItem(ctx context.Context, item string) string {
	switch item {
	case "branch":
		r.askPullRequest()
		now, _ := r.work.Repository(ctx)
		return branchWords(now)
	case "resets":
		return resetWords(r.limitsNow(ctx), r.leading(), time.Now())
	}
	return ""
}

// askPullRequest lets the next look at the repository have the number: GitHub is asked,
// which can take a while.
func (r *root) askPullRequest() { r.beside.Go(func() { r.work.PullRequest(r.life) }) }

func branchWords(now work.Repository) string {
	text := cmp.Or(now.Branch, now.Commit)
	if text != "" && now.Dirty > 0 {
		text += fmt.Sprintf(" ?%d +%d -%d", now.Dirty, now.Added, now.Removed)
	}
	if now.PullRequest > 0 {
		text += fmt.Sprintf(", PR #%d", now.PullRequest)
	}
	return text
}

// resetWords is when the first limit of the leading engine is full again.
func resetWords(all []engines.Limit, engine string, now time.Time) string {
	var first time.Time
	for _, l := range all {
		if l.Engine == engine && l.Resets.After(now) && (first.IsZero() || l.Resets.Before(first)) {
			first = l.Resets
		}
	}
	switch {
	case first.IsZero():
		return ""
	case first.Sub(now) < 24*time.Hour:
		return "resets " + first.Local().Format("15:04")
	}
	return "resets " + first.Local().Format("Mon 15:04")
}
