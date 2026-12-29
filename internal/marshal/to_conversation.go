package marshal

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the conversation branch needs, answered by the engines and the project
// branch.

func (r *root) needsOfConversation() conversation.Needs {
	return conversation.Needs{
		Engine: r.engineOfConversation(),
		Store:  r.storeOfConversation(),
		Start: func() conversation.EngineChoice {
			start := r.lead()
			return conversation.EngineChoice{Engine: cmp.Or(start.Engine, r.leading()), Model: start.Model, Effort: start.Effort}
		},
		DefaultAccount: func(engine string) string { return r.accountOf(engine).ID },
		StartMode:      r.startMode,
		UsualEffort:    r.usualEffort,
		TitlesFor:      r.titlesFor,
		KnownFor:       r.known,
		KnownForSecond: r.knownForSecond,
		Work:           r.workNow,
		Outcome:        r.outcomeOf,
		Advised:        r.advised,
		Alone:          r.alone,
		TreeProtocol:   r.protocolOfLead,
		ReplayFor:      r.replayFor,
		TakeOver:       r.takeOver,
		Tell: func(sentence string) {
			r.note("conversation", sentence)
			r.before.tell(sentence)
		},
	}
}

// titlesOf are the names of an engine and a model for the screen, "" for one that is not
// known. An open session tells the names before the list of the models is read. It reads what
// the engine told before and starts nothing.
func (r *root) titlesOf(engine, model string) (engineTitle, modelTitle string) {
	return r.titlesFor(engine, "", model)
}

// titlesFor is titlesOf for a conversation with an account of its own, which can have other
// models than the one in Settings.
func (r *root) titlesFor(engine, account, model string) (engineTitle, modelTitle string) {
	for _, e := range r.engines.Engines() {
		if e.Name != engine {
			continue
		}
		engineTitle = e.Title
		for _, m := range slices.Concat(e.Soon.List, e.Models.List, r.engines.Known(engine, cmp.Or(account, r.accounts()[engine])).List) {
			if m.ID == model {
				modelTitle = cmp.Or(m.Runs, m.Name) // the usual one is called after what it stands for
			}
		}
	}
	return engineTitle, modelTitle
}

// usualEffort is the effort that the windows show for a model when none was chosen, "" when
// it is not known. It says the same as asChosen, starts nothing and waits for no engine.
func (r *root) usualEffort(engine, model string) string {
	if start := r.start(); start.Engine == engine && start.Model == model && start.Effort != "" {
		return start.Effort
	}
	for _, m := range r.engines.Known(engine, r.accounts()[engine]).List {
		if m.ID == model {
			return m.UsualEffort
		}
	}
	return ""
}

func (r *root) engineOfConversation() conversation.Engine {
	return conversation.Engine{
		OpenTelling: func(ctx context.Context, c conversation.EngineChoice, say func(line string)) (conversation.Session, error) {
			t := r.newTalk()
			t.held = r.treeNow().Held
			// The session keeps the account that it begins with, whatever is chosen in Settings since.
			account := cmp.Or(c.Account, r.accounts()[c.Engine])
			order := engines.Order{
				Engine: c.Engine, Account: account, Folder: r.opened.Folder, Model: c.Model, Effort: c.Effort, Resume: c.Resume, Copy: c.ResumeCopy,
				Tools: r.chatTools(c.Conversation), Mode: c.PermissionMode, ModesChanged: t.wake, ToolTitle: r.stepTitle(c.Conversation), TellStart: true,
			}
			if c.Advises {
				order.Tools, order.Advises = r.lookupTools(), true
			}
			if c.Resume != "" && c.ReplayRevision != r.replayRevision() { // it knows what was forgotten meanwhile
				order.Resume, order.Copy = "", false
			}
			s, failure := r.openSession(ctx, order, true, say)
			if failure != nil && failure.Gone && !failure.AccountGone { // the engine has forgotten it, so it is told again what was said
				order.Resume, order.Copy = "", false
				s, failure = r.openSession(ctx, order, true, say)
			}
			if failure != nil {
				return nil, toFailure(failure)
			}
			t.session, t.engine, t.account, t.resumed = s, c.Engine, account, order.Resume != ""
			t.conversation, t.advises = c.Conversation, c.Advises
			modes := r.engines.Modes(s)
			t.knows(cmp.Or(c.PermissionMode, modes.Now))
			model, effort := r.engines.Chosen(s) // a message that names just these goes on in this session
			t.choice, t.modes = work.EngineChoice{Engine: c.Engine, Model: cmp.Or(c.Model, model), Effort: cmp.Or(c.Effort, effort)}, modes.List
			t.engineTitle, t.modelTitle = r.titlesFor(c.Engine, account, t.choice.Model)
			if !c.Advises && ctx.Err() == nil { // the conversation's talk is the lead's, and so is its mode; one opened early may be unwanted by now
				r.talks.opened(c.Conversation, c.Engine, t)
			}
			return t, nil
		},
		SetMode: func(ctx context.Context, s conversation.Session, mode string) error {
			t := s.(*talk)
			now, failure := r.engines.SetMode(ctx, t.session, mode)
			if failure != nil {
				return toFailure(failure)
			}
			if now.Now != "" && now.Now != mode { // it may allow more than the user has chosen
				t.wake(now) // the windows show the one that holds as soon as this message is over
				return &conversation.Failure{Text: t.engineTitle + " did not take the permission mode “" + nameOfMode(now, mode) + "” and is in “" +
					nameOfMode(now, now.Now) + "”, so nothing was sent. Choose the mode for this conversation, then send your message again."}
			}
			t.knows(mode)
			return nil
		},
		SetModel: func(ctx context.Context, s conversation.Session, model, effort string) error {
			t := s.(*talk)
			now, failure := r.engines.SetModel(ctx, t.session, model, effort)
			if failure != nil {
				return toFailure(failure)
			}
			nowModel, nowEffort := r.engines.Chosen(t.session)
			choice := work.EngineChoice{Engine: t.engine, Model: cmp.Or(model, nowModel), Effort: cmp.Or(effort, nowEffort)}
			_, title := r.titlesFor(t.engine, t.account, choice.Model)
			t.mu.Lock() // only now: a session can ask for these while it is locked, see stepTitle
			defer t.mu.Unlock()
			t.choice, t.modes, t.modelTitle = choice, now.List, title
			return nil // the conversation sets its permission mode again, or the next reply tells it
		},
		Chosen: func(s conversation.Session) (model, effort string) { return r.engines.Chosen(s.(*talk).session) },
		Modes: func(s conversation.Session) conversation.Modes {
			now := r.engines.Modes(s.(*talk).session)
			return conversation.Modes{Now: now.Now, List: convert(now.List, func(m engines.Mode) conversation.Mode { return conversation.Mode(m) })}
		},
		Reads: func(engine string) conversation.Reading {
			return conversation.Reading{Holds: r.adviceOf(engine).Can,
				Modes: convert(r.modesOf(engine).List, func(m engines.Mode) conversation.Mode { return conversation.Mode(m) })}
		},
		Notes: func(s conversation.Session) []string {
			notes := slices.Clone(r.engines.Notes(s.(*talk).session))
			now, _ := r.settings.Values()
			for _, u := range now.Unread { // a conversation starts all the same, and one line says so
				if slices.Contains([]string{"accounts", "engines", "claude-services", "memory"}, u.ID) {
					notes = append(notes, u.Sentence)
				}
			}
			for _, sentence := range notes {
				r.note("engine", sentence)
			}
			return notes
		},
		Alive: func(s conversation.Session) bool { // one with the tools of before is opened anew and goes on
			t := s.(*talk)
			return t.held == r.treeNow().Held && r.engines.Alive(t.session)
		},
		ProcessAlive: func(s conversation.Session) bool { return r.engines.Alive(s.(*talk).session) },
		Send: func(ctx context.Context, s conversation.Session, m conversation.EngineMessage) <-chan conversation.Event {
			t := s.(*talk)
			ordinary := func() <-chan conversation.Event { return r.sendIfStill(ctx, t, m) }
			if r.plansTree(t) {
				return r.planFirst(ctx, t, ordinary)
			}
			return ordinary()
		},
		Add: func(ctx context.Context, s conversation.Session, m conversation.EngineMessage) error {
			var failure *engines.Failure
			if !r.ifStill(m.ReplayRevision, func() { failure = r.engines.Add(ctx, s.(*talk).session, toEngineMessage(m)) }) {
				return errors.New(r.whyNotSent(forgottenMeanwhile))
			}
			if failure != nil && failure.Uncertain {
				return conversation.ErrUnconfirmed
			}
			return failed(failure)
		},
		Key:     func(s conversation.Session) string { return r.engines.EngineID(s.(*talk).session) },
		Resumed: func(s conversation.Session) bool { return s.(*talk).resumed },
		Answer: func(s conversation.Session, question, choice string) error {
			t := s.(*talk)
			if r.branches.answered(question, choice) {
				return nil
			}
			if asked, err := r.answerPlan(t, question, choice); asked {
				return err
			}
			return r.answer(t.session, question, choice)
		},
		Cancel: func(s conversation.Session) error {
			s.(*talk).stopPlan()
			r.engines.Cancel(s.(*talk).session)
			return nil
		},
		Close: func(s conversation.Session) {
			if r.life.Err() == nil { // while Marshal is closed the engines end all at once, see endAll
				_ = r.engines.Close(s.(*talk).session)
			}
		},
	}
}

func toEngineMessage(m conversation.EngineMessage) engines.Message {
	return engines.Message{Text: m.Text, Context: true, Steps: true, Waits: true, Anew: true,
		Files: convert(m.Files, func(f conversation.File) engines.File { return engines.File{Path: f.Path, Name: f.Name} })}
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

func toFailure(f *engines.Failure) *conversation.Failure {
	return &conversation.Failure{Text: f.Text, Button: toButton(f.Button), SignIn: toSignIn(f.Button), Limit: toLimit(f.Limit), Missing: f.Missing, AccountGone: f.AccountGone}
}

func toLimit(l engines.LimitReached) *conversation.Limit {
	if !l.Reached {
		return nil
	}
	return &conversation.Limit{Until: l.Resets}
}

func toButton(b *engines.Button) *conversation.Button {
	if b == nil {
		return nil
	}
	return &conversation.Button{Title: b.Label, Address: b.Page}
}

func toSignIn(b *engines.Button) *conversation.SignIn {
	if b == nil || b.SignIn == "" {
		return nil
	}
	return &conversation.SignIn{Engine: b.SignIn, Account: b.Account}
}

func fromEngine(e engines.Event) conversation.Event {
	if withdrawn(e) {
		return conversation.Event{Kind: conversation.Withdrawn, Question: conversation.Question{ID: e.Question.ID}}
	}
	switch e.Kind {
	case engines.KindText:
		return conversation.Event{Kind: conversation.TextPiece, Text: e.Text}
	case engines.KindThinking:
		return conversation.Event{Kind: conversation.Thinking, On: e.Thinking.On, Text: e.Thinking.Text}
	case engines.KindActivity:
		return conversation.Event{Kind: conversation.ActivityStep, Activity: conversation.Activity{
			ID: e.Activity.ID, Title: e.Activity.Title, State: activityFromEngine[e.Activity.State],
			Output: outputWith(e.Activity.Output, e.Activity.Why), Cut: e.Activity.Cut, Change: e.Activity.Change, Took: e.Activity.Took, Declined: e.Activity.Declined}}
	case engines.KindQuestion:
		return conversation.Event{Kind: conversation.Asked, Question: conversation.Question{
			ID: e.Question.ID, Text: e.Question.Text, Reason: e.Question.Reason, Plan: e.Question.Plan,
			Choices: convert(e.Question.Choices, func(c engines.Choice) conversation.Choice {
				return conversation.Choice{ID: c.ID, Label: c.Label, No: c.No}
			})}}
	case engines.KindTodo:
		return conversation.Event{Kind: conversation.StepsTold, Steps: convert(e.Todo, func(s engines.TodoStep) conversation.Step {
			return conversation.Step{Text: s.Text, State: activityFromEngine[s.State]}
		})}
	case engines.KindRetry:
		return conversation.Event{Kind: conversation.TriesAgain, Text: e.Retry}
	case engines.KindAnew:
		return conversation.Event{Kind: conversation.WrittenAnew, Text: e.Anew}
	case engines.KindWaits:
		return conversation.Event{Kind: conversation.Progress, Text: e.Waits}
	case engines.KindQuiet:
		return conversation.Event{Kind: conversation.CommandQuiet, Quiet: conversation.Quiet(e.Quiet)}
	case engines.KindContext:
		return conversation.Event{Kind: conversation.ContextFilled, Context: conversation.Context{Used: int(e.Context.Used), Size: int(e.Context.Size)}}
	case engines.KindFinished:
		return conversation.Event{Kind: conversation.Finished, Facts: conversation.Facts{
			Engine: e.Finished.Engine, Model: e.Finished.Model,
			TokensIn: int(e.Finished.TokensIn), TokensOut: int(e.Finished.TokensOut)}}
	}
	return conversation.Event{Kind: conversation.Failed, Text: e.Failed.Text, Button: toButton(e.Failed.Button), SignIn: toSignIn(e.Failed.Button), Limit: toLimit(e.Failed.Limit),
		Facts: conversation.Facts{Engine: e.Failed.Engine, Model: e.Failed.Model,
			TokensIn: int(e.Failed.TokensIn), TokensOut: int(e.Failed.TokensOut)}}
}

// outputWith is what a step shows when it is opened: what it printed, and why it failed.
func outputWith(printed, why string) string {
	if printed == "" || strings.Contains(printed, why) {
		return cmp.Or(printed, why)
	}
	return strings.TrimRight(printed, "\n") + "\n" + why
}

var activityFromEngine = map[engines.State]conversation.ActivityState{
	engines.Started: conversation.ActivityStarted,
	engines.Done:    conversation.ActivityDone,
	engines.Broken:  conversation.ActivityFailed,
	engines.Waiting: conversation.StepWaiting,
}
