package marshal

import (
	"context"
	"strings"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/web"
)

// What the Web window needs, and its conversation, answered by the conversation,
// the engines and the project branch. Its other sections are in to_web_*.go.

func (r *root) needsOfWeb() web.Needs {
	return web.Needs{
		PreviousSession: r.previous,
		Close:           r.leave,
		Busy:            r.atWork,
		Conversation:    r.conversationOfWeb(),
		Settings:        r.settingsOfWeb(),
		Work:            r.workOfWeb(),
		Map:             r.mapOfWeb(),
		Tree:            r.treeOfWeb(),
		Memory:          r.memoryOfWeb(),
		Copies:          r.copiesOfWeb(),
		Install:         r.installOfWeb(),
		Team:            r.teamOfWeb(),
		Limits: web.LimitsNeeds{LimitsFor: func(ctx context.Context, engine, model string) ([]web.Account, error) {
			return convert(r.allLimits(ctx), func(a engines.Account) web.Account {
				if engine == toWebEngineID(a.Engine) && model != "" { // the one that the page shows
					return r.toWebAccount(a, model)
				}
				return r.toWebAccount(a, r.modelNow(a.Engine))
			}), nil
		}},
		Computer: web.ComputerNeeds{Helpers: r.engines.ActiveHelpers, Read: func(ctx context.Context) (web.Reading, error) {
			now, err := r.computer.now(ctx)
			return toWebReading(now), err
		}, Running: func() ([]web.ComputerRunning, error) {
			all, err := r.opened.Running()
			return convert(all, func(m project.Running) web.ComputerRunning {
				return web.ComputerRunning{Folder: m.Folder, Name: m.Name, Started: m.Started, Self: m.Self, Same: m.Same}
			}), err
		}, Figures: func() ([]web.ComputerFigure, error) {
			all, err := r.opened.Figures()
			return convert(all, toWebFigure), err
		}},
		Browsers: browsersOf(r.opened),
		Logs: web.LogsNeeds{LastLines: func(n int) ([]web.LogLine, error) {
			lines, err := r.opened.LastLines(n)
			return convert(lines, func(l project.Line) web.LogLine { return web.LogLine{Time: l.Time, Text: lineShown(l), Kind: l.Kind} }), err
		}},
	}
}

func browsersOf(p *project.Project) web.Browsers {
	return web.Browsers{
		Kept: func() ([]byte, error) { return bytesOf(p.Get(browserKind, browserKey)) },
		Keep: func(data []byte) error {
			return p.Put(project.Record{Kind: browserKind, Key: browserKey, Bytes: data})
		},
	}
}

func toWebFigure(f project.Figure) web.ComputerFigure {
	out := web.ComputerFigure{Kind: string(f.Kind), About: f.About, Count: f.Count, Usual: int64(f.Usual), Most: int64(f.Longest)}
	if f.Kind == project.FigureMemory {
		out.Usual, out.Most = int64(f.UsualMemory), int64(f.LargestMemory)
	}
	return out
}

func (r *root) conversationOfWeb() web.ConversationNeeds {
	one := func(e toldEvent) web.Event {
		if e.functions != nil {
			return web.Event{Kind: web.CommandsTold, Conversation: e.Conversation, Commands: toWebCommands(e.functions)}
		}
		return toWebEvent(e.Event)
	}
	search := func(ctx context.Context, text string) ([]web.Found, error) {
		all, err := r.find(ctx, text)
		return convert(all, func(f conversation.Found) web.Found {
			return web.Found{Conversation: f.Conversation, Title: f.Title, Excerpt: f.Excerpt,
				Note: earlierNote(f.Conversation), ReadOnly: isEarlier(f.Conversation)}
		}), err
	}
	needs := web.ConversationNeeds{
		Send: func(ctx context.Context, m web.Message) <-chan web.Event {
			said := r.fromPage(fromWebMessage(m))
			return r.withSilence(context.Background(), relay(r.withFunctions(r.eachEnd(context.Background(), r.takeFromPage(ctx, said), asksBoth(said))), one))
		},
		Uploads:    r.uploads,
		GetReady:   func(m web.Message) { r.getReady(fromWebMessage(m)) },
		Answer:     r.conversation.Answer,
		AnswerWith: r.conversation.AnswerWith,
		StopTurn:   func(id, turn string) error { return r.stopReply(id, turn, "") },
		Queue: &web.Queue{
			Add: func(m web.Message) error { return r.queue(r.fromPage(fromWebMessage(m))) },
			List: func(id string) ([]web.Queued, error) {
				all, err := r.waitingIn(id)
				return convert(all, toWebQueued), err
			},
			Edit:    r.editWaiting,
			Move:    r.conversation.MoveWaiting,
			Remove:  r.conversation.RemoveWaiting,
			GoOn:    r.goOn,
			SendNow: r.sendNow,
		},
		Two: &web.Two{
			Advising: func(engine string) web.Advising { return web.Advising(r.advising(fromWebEngineID(engine))) },
			Keep: func(id string, lead web.Voice, second *web.Voice) error {
				return r.keepVoices(id, fromWebVoice(lead), fromWebSecond(second))
			},
			Kept: func(id string) (web.Voice, *web.Voice, bool) {
				now, known := r.goesOn(id)
				return web.Voice{Engine: toWebEngineID(now.Engine), Model: now.Model, Effort: now.Effort}, toWebSecond(now.Second), known
			},
			StopTurn: func(id, turn string, who web.Who) error { return r.stopReply(id, turn, fromWebWho[who]) },
		},
		SendAgain: r.sendAgain,
		Leave:     r.conversation.Leave,
		CutOffs: func() ([]web.CutOff, error) {
			all, err := r.conversation.CutOffs()
			return convert(all, func(c conversation.CutOff) web.CutOff {
				return web.CutOff{Conversation: c.Conversation, Title: c.Title, Second: c.Who == conversation.SeatSecond}
			}), err
		},
		Pin: r.pin,
		Waiting: func() ([]web.Waiting, error) {
			all, err := r.questions()
			return convert(all, func(q waitingQuestion) web.Waiting {
				return web.Waiting{Conversation: q.Conversation, Title: q.Title, Question: q.Question}
			}), err
		},
		Follow: func(ctx context.Context, id string) (<-chan web.Event, bool) {
			events, runs := r.conversation.Follow(ctx, id)
			if !runs {
				return nil, false
			}
			return r.withSilence(ctx, relayUntil(ctx, r.withFunctions(r.eachEnd(ctx, events, false)), one)), true
		},
		Start: func() (engine, model, effort string) {
			start := r.lead()
			return toWebEngineID(start.Engine), start.Model, start.Effort
		},
		StartModes: func() map[string]string {
			now, _ := r.settings.Values() // with an error none is known, and a message then says so
			modes := map[string]string{}
			for engine, mode := range now.Permissions {
				modes[toWebEngineID(engine)] = mode
			}
			return modes
		},
		Conversations: func() ([]web.Summary, error) {
			all, err := r.conversations()
			return convert(all, func(s conversation.Summary) web.Summary {
				return web.Summary{ID: s.ID, Title: s.Title, Last: s.Last, Note: earlierNote(s.ID), ReadOnly: isEarlier(s.ID), Pinned: s.Pinned}
			}), err
		},
		Open: func(id string) ([]web.Turn, error) {
			turns, err := r.turns(id)
			return convert(turns, toWebTurn), err
		},
		Search: search,
		Rename: r.rename,
		Delete: r.delete,
		Engines: func(ctx context.Context) ([]web.Engine, error) {
			all, coming, err := r.offersSoon(ctx)
			return convert(all, func(o offer) web.Engine {
				e := toWebEngine(o)
				if coming && !o.models.Read && e.Coming == "" { // else the page would take the names for all there is to know
					e.Coming = "It is being asked."
				}
				e.Commands = toWebCommands(r.functionsOf(o.engine.Name))
				return e
			}), err
		},
		Project: func() (web.Project, error) {
			p := web.Project{Name: r.opened.Name, Folder: r.opened.Folder}
			r.askPullRequest()
			if now, there := r.work.Repository(r.life); there {
				p.Branch, p.Dirty, p.Added, p.Removed, p.PullRequest = now.Branch, now.Dirty, now.Added, now.Removed, now.PullRequest
			}
			return p, nil
		},
		News: func(ctx context.Context) <-chan string {
			return some(ctx, r.told(ctx), func(n notice) (string, bool) { return n.text, n.id == "" })
		},
		Told: func(ctx context.Context) <-chan web.Notice {
			return some(ctx, r.told(ctx), func(n notice) (web.Notice, bool) { // each needs an ID here; the page asks about a moved folder by itself
				return web.Notice{ID: n.id, Text: n.text, Lines: n.lines, Place: toWebPlace[n.leads]}, n.id != "" && n.id != movedFolder
			})
		},
		Remarked: func(ctx context.Context) <-chan string {
			return some(ctx, r.conversation.Watch(ctx), func(n conversation.News) (string, bool) { return n.Conversation, n.Kind == conversation.NewsRemarked })
		},
		PutAway: func(id string) { r.putAway(id, false) },
		ModesMoved: func(ctx context.Context) <-chan web.ModeMoved {
			out := make(chan web.ModeMoved)
			go func() {
				defer close(out)
				for n := range r.conversation.Watch(ctx) {
					if n.Kind != conversation.NewsMode {
						continue
					}
					select {
					case out <- web.ModeMoved{Conversation: n.Conversation, Turn: n.Turn, Mode: n.PermissionMode}:
					case <-ctx.Done():
						return
					}
				}
			}()
			return out
		},
		Copy: func(id, before string) (web.Copied, error) {
			c, err := r.copyConversation(id, before)
			return web.Copied{ID: c.ID, Text: c.Text, Files: convert(c.Files, toWebFile), GoesOn: toWebGoesOn(c.GoesOn)}, err
		},
		GoesOn: func(id string) (web.GoesOn, bool) {
			now, known := r.goesOn(id)
			return toWebGoesOn(now), known
		},
		Elsewhere: func(ctx context.Context) ([]web.Talk, []string, error) {
			all, notes := r.elsewhere(ctx)
			return convert(all, r.toWebTalk), notes, nil
		},
	}
	if r.mapped != nil {
		needs.Files = r.mapped.Files
	}
	return needs
}

var toWebPlace = map[leads]web.NoticePlace{toSettings: web.ToSettings, toMemory: web.ToMemory, toBranches: web.ToBranches}

func (r *root) toWebTalk(c project.EngineConversation) web.Talk {
	out := web.Talk{ID: earlierMark + c.ID, Title: c.Title, Last: c.Time}
	for _, e := range r.engines.Engines() {
		if e.Title == c.Engine {
			out.Engine = toWebEngineID(e.Name)
		}
	}
	return out
}

func fromWebMessage(m web.Message) conversation.Message {
	return conversation.Message{
		Conversation: m.Conversation, Text: m.Text, About: m.About, AboutName: m.AboutName,
		Files:  convert(m.Files, func(f web.File) conversation.File { return conversation.File{Path: f.Path, Name: f.Name} }),
		Engine: fromWebEngineID(m.Engine), Model: m.Model, Effort: m.Effort, PermissionMode: m.Mode,
		Second: fromWebSecond(m.Second), Who: fromWebWho[m.Who], Discuss: m.Discuss,
	}
}

func toWebQueued(w conversation.Waiting) web.Queued {
	return web.Queued{ID: w.ID, Text: w.Text, Files: convert(w.Files, toWebFile), Held: w.Held, About: w.AboutName, Who: toWebWho[w.Who], Discuss: w.Discuss}
}

func toWebFile(f conversation.File) web.File { return web.File{Path: f.Path, Name: f.Name} }

// toWebCommands leaves out what a message cannot begin with a slash for, which is all
// that the page can write.
func toWebCommands(all []engines.Function) []web.Command {
	var out []web.Command
	for _, f := range all {
		if name, ok := strings.CutPrefix(f.Text, "/"); ok {
			out = append(out, web.Command{Name: name, About: f.About, Hint: f.Asks})
		}
	}
	return out
}

// The Web page knows Antigravity as "agy".
const antigravity = "antigravity"

func toWebEngineID(id string) string {
	if id == antigravity {
		return "agy"
	}
	return id
}

func fromWebEngineID(id string) string {
	if id == "agy" {
		return antigravity
	}
	return id
}

var (
	toWebWho   = map[conversation.Seat]web.Who{"": web.Both, conversation.SeatLead: web.OnlyLead, conversation.SeatSecond: web.OnlySecond}
	fromWebWho = map[web.Who]conversation.Seat{web.Both: "", web.OnlyLead: conversation.SeatLead, web.OnlySecond: conversation.SeatSecond}
)

func fromWebVoice(v web.Voice) conversation.Voice {
	return conversation.Voice{Engine: fromWebEngineID(v.Engine), Model: v.Model, Effort: v.Effort}
}

// fromWebSecond keeps nil. In a message it leaves the second that a conversation has: a
// press on the page is kept at once, so the page has none only when it has not heard of it.
func fromWebSecond(v *web.Voice) *conversation.Voice {
	if v == nil {
		return nil
	}
	second := fromWebVoice(*v)
	return &second
}

func toWebSecond(v *conversation.Voice) *web.Voice {
	if v == nil {
		return nil
	}
	return &web.Voice{Engine: toWebEngineID(v.Engine), Model: v.Model, Effort: v.Effort}
}

func toWebGoesOn(s conversation.Settings) web.GoesOn {
	return web.GoesOn{Engine: toWebEngineID(s.Engine), Model: s.Model, Effort: s.Effort, Mode: s.PermissionMode}
}

func toWebEngine(o offer) web.Engine {
	out := web.Engine{ID: toWebEngineID(o.engine.Name), Model: o.models.Usual, Models: convert(o.models.List, func(m engines.Model) web.Model {
		return web.Model{ID: m.ID, Name: m.Name, Meaning: m.About, Effort: m.UsualEffort,
			Efforts: convert(m.Efforts, func(e engines.Effort) web.Effort { return web.Effort{ID: e.ID, Name: e.Name} })}
	}), Modes: convert(o.engine.Modes.List, func(m engines.Mode) web.Mode {
		return web.Mode{ID: m.ID, Name: m.Name, About: m.About, Start: m.ID == o.engine.Modes.Usual}
	}), Coming: o.engine.Doing}
	if o.models.Read && out.Models == nil {
		out.Models = []web.Model{} // it offers no choice, which is not the same as not known yet
	}
	return out
}

var (
	toWebKind = map[conversation.EventKind]web.EventKind{
		conversation.TextPiece:     web.TextPiece,
		conversation.Thinking:      web.Thinking,
		conversation.ActivityStep:  web.ActivityStep,
		conversation.Asked:         web.Asked,
		conversation.Answered:      web.Answered,
		conversation.Withdrawn:     web.Answered,
		conversation.ContextFilled: web.ContextFigure,
		conversation.Note:          web.Note,
		conversation.Finished:      web.Finished,
		conversation.Failed:        web.Failed,
		conversation.Progress:      web.Progress,
		conversation.ModeChanged:   web.ModeChanged,
		conversation.AddedToTurn:   web.Added,
		conversation.TriesAgain:    web.TriesAgain,
		conversation.CommandQuiet:  web.CommandQuiet,
		conversation.WrittenAnew:   web.WrittenAnew,
		conversation.StepsTold:     web.StepsTold,
		conversation.Exchanged:     web.Exchanged,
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
		Kind: toWebKind[e.Kind], Conversation: e.Conversation, Text: e.Text, On: e.On, Mode: e.PermissionMode,
		Activity: toWebActivity(e.Activity), Question: toWebQuestion(e.Question),
		Facts: toWebFacts(e.Facts), Stopped: e.Stopped, EndedByMarshal: e.EndedByMarshal, Unchanged: e.Unchanged, Turn: e.Turn, Steps: convert(e.Steps, toWebStep), Quiet: web.Quiet(e.Quiet),
		SignIn: toWebSignIn(e.SignIn), Missing: e.Missing || e.Useless || e.AccountGone, Limited: e.Limited, Held: e.Held, Second: e.Voice == conversation.SeatSecond,
	}
	switch {
	case e.Kind == conversation.Withdrawn:
		out.Question.Withdrawn = true
	case e.Kind == conversation.AddedToTurn && e.Added != nil:
		out.Added = toWebAdded(*e.Added)
	case e.Kind == conversation.Exchanged && e.Exchange != nil:
		out.Exchange = toWebExchange(*e.Exchange)
	case e.Kind == conversation.ContextFilled:
		out.Facts.ContextUsed, out.Facts.ContextSize = e.Context.Used, e.Context.Size
	case e.Kind == conversation.Failed && e.Button != nil:
		out.Kind, out.Button = web.FailedWithButton, toWebButton(e.Button)
	}
	return out
}

var toWebStepState = map[conversation.ActivityState]string{
	conversation.StepWaiting:     web.StepWaiting,
	conversation.ActivityStarted: web.ActivityStarted,
	conversation.ActivityDone:    web.ActivityDone,
}

func toWebStep(s conversation.Step) web.Step {
	return web.Step{Text: s.Text, State: toWebStepState[s.State]}
}

func toWebSignIn(s *conversation.SignIn) *web.SignIn {
	if s == nil {
		return nil
	}
	return &web.SignIn{Engine: toWebEngineID(s.Engine), Account: s.Account}
}

func toWebButton(b *conversation.Button) web.Button {
	if b == nil {
		return web.Button{}
	}
	return web.Button(*b)
}

func toWebActivity(a conversation.Activity) web.Activity {
	return web.Activity{ID: a.ID, Title: a.Title, State: toWebActivityState[a.State], Output: a.Output, Cut: a.Cut, Change: a.Change, Took: a.Took, Declined: a.Declined}
}

func toWebQuestion(q conversation.Question) web.Question {
	return web.Question{ID: q.ID, Text: q.Text, Reason: q.Reason, Plan: q.Plan, At: q.At, Answer: q.Answer, Words: q.Words,
		Choices: convert(q.Choices, func(c conversation.Choice) web.Choice { return web.Choice(c) })}
}

func toWebFacts(f conversation.Facts) web.Facts {
	return web.Facts{Engine: f.Engine, Model: f.Model, TokensIn: f.TokensIn, TokensOut: f.TokensOut, Duration: f.Duration, Worked: f.Worked, Sent: f.Sent,
		ContextUsed: f.ContextUsed, ContextSize: f.ContextSize}
}

func toWebTurn(t conversation.Turn) web.Turn {
	out := web.Turn{
		ID: t.ID, Text: t.Text, About: t.AboutName,
		Files:  convert(t.Files, toWebFile),
		Engine: toWebEngineID(t.Engine), Model: t.Model, Effort: t.Effort, Mode: t.PermissionMode,
		Reply: toWebReply(t.Notes, t.Reply),
		State: toWebTurnState[t.State], Failure: t.Failure, Button: toWebButton(t.Button), Facts: toWebFacts(t.Facts), CutOff: t.CutOff, EndedByMarshal: t.EndedByMarshal,
		SignIn: toWebSignIn(t.SignIn), Missing: t.Missing || t.Useless || t.AccountGone, Limited: t.Limited, Held: t.Held, Steps: convert(t.Steps, toWebStep), After: t.After, Withheld: t.Withheld, Unchanged: t.Unchanged,
	}
	if t.Second != nil {
		out.Who = toWebWho[t.Who]
	}
	if by, s := t.Second, t.SecondReply; by != nil && s != nil {
		out.Second = &web.Turn{Engine: toWebEngineID(by.Engine), Model: by.Model, Effort: by.Effort,
			Reply: toWebReply(s.Notes, s.Reply), State: toWebTurnState[s.State], Failure: s.Failure, Button: toWebButton(s.Button), SignIn: toWebSignIn(s.SignIn),
			Missing: s.Missing || s.Useless || s.AccountGone, Limited: s.Limited, Held: s.Held, Steps: convert(s.Steps, toWebStep), Facts: toWebFacts(s.Facts), CutOff: s.CutOff, EndedByMarshal: s.EndedByMarshal}
	}
	return out
}

func toWebReply(notes []string, reply []conversation.Part) []web.Part {
	return append(convert(notes, func(note string) web.Part { return web.Part{Note: note} }), convert(reply, toWebPart)...)
}

func toWebAdded(a conversation.Added) *web.AddedWords {
	return &web.AddedWords{Text: a.Text, Files: convert(a.Files, toWebFile)}
}

// quietWords says that a command may wait for somebody.
func quietWords(command string) string { return "It has printed nothing for a while: " + command }

// toWebExchange passes the words for kinds and results on as they are: both branches write
// them alike.
func toWebExchange(x conversation.Exchange) web.Exchange {
	return web.Exchange{Number: x.Number, Kind: web.ExchangeKind(x.Kind), Result: web.ExchangeResult(x.Result), CutShort: x.CutShort, Why: x.Why, Refused: x.Refused}
}

func toWebPart(p conversation.Part) web.Part {
	out := web.Part{Text: p.Text, Thought: p.Thought}
	if p.Exchange != nil {
		x := toWebExchange(*p.Exchange)
		out.Exchange = &x
	}
	if p.Activity != nil {
		a := toWebActivity(*p.Activity)
		out.Activity = &a
	}
	if p.Added != nil {
		out.Added = toWebAdded(*p.Added)
	}
	if p.Question != nil {
		q := toWebQuestion(*p.Question)
		out.Question = &q
	}
	return out
}
