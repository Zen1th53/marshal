package marshal

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settings"
	"github.com/Zen1th53/marshal/internal/work"
)

// needsOfWork is what the work branch needs, answered by the engines and the
// project branch. With a state folder of its own a trial keeps its workers there
// too; otherwise the work branch has its own place for them, because worktrees
// can hold links, which do not belong in the state folder of a user.
func (r *root) needsOfWork(state string) work.Needs {
	needs := work.Needs{
		Tree:         r.treeOfWork,
		Folder:       r.opened.Folder,
		Start:        func() work.EngineChoice { return work.EngineChoice(r.startOrLeading()) },
		Worker:       r.usualWorker,
		Rules:        r.rulesOfWork,
		Conversation: r.conversationForWork,
		StartMode: func(engine string) work.Mode {
			mode, err := r.startMode(engine)
			if err != nil {
				return work.Mode{} // then the worker is not opened, and says why
			}
			known := r.modesOf(engine)
			return modeForWork(known.List, cmp.Or(mode, known.Usual))
		},
		Titles:        r.titlesOf,
		Known:         r.knownFor,
		ReplyLanguage: r.wishes,
		MayTell:       r.mayTell,
		Engines: func() []work.Named {
			var all []work.Named
			for _, e := range r.usable() {
				if e.Found {
					all = append(all, work.Named{ID: e.Name, Name: e.Title})
				}
			}
			return all
		},
		Happened: func(h work.Happening) {
			if h.What == "check" && h.Text == "finished" {
				r.measureCheck()
			}
			if h.What == "merge" && h.Text == "finished" && h.Run != "" {
				r.mergedAlone(h.Run, h.Conversation)
				return
			}
			if h.What == "join" {
				r.connectedAgain(h)
			}
			if h.What == "decline" && h.Text == "finished" {
				r.sayOfRun(h.Run, "")
			}
			r.noteOrdered(h)
		},
		Awake: state == "", // a trial has a state folder of its own and starts no program for this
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
			OpenFor: func(ctx context.Context, o work.Opening) (work.Session, error) {
				return r.openWorker(ctx, o, r.workTools(o.Folder))
			},
			Mode: func(s work.Session) work.Mode {
				now := r.engines.Modes(s.(worker).session)
				for _, m := range now.List {
					if m.ID == now.Now {
						return work.Mode{ID: m.ID, Name: m.Name}
					}
				}
				return work.Mode{ID: now.Now, Name: now.Now}
			},
			Key: func(s work.Session) string {
				return keyOfWorker(r.engines.EngineID(s.(worker).session), s.(worker).revision)
			},
			Send: func(ctx context.Context, s work.Session, m work.Message) <-chan work.Event {
				return r.sendWorker(ctx, s.(worker), m)
			},
			Answer: func(s work.Session, question, choice string) error {
				return r.answer(s.(worker).session, question, choice)
			},
			Cancel: func(s work.Session) error {
				r.engines.Cancel(s.(worker).session)
				return nil
			},
			Close: func(s work.Session) { _ = r.engines.Close(s.(worker).session) },
		},
	}
	if r.mapped != nil {
		needs.BranchProtocol, needs.CanCheckTree = r.ownBranch, r.hasAcceptedMap
		needs.Resolve, needs.OpenWorker, needs.CheckTree, needs.FollowTree, needs.AcceptedBreaks = r.resolve, r.openInBranch, r.checkTree, r.followTree, r.keepBreaks
		needs.DropBranch = r.dropBranch
	}
	if state != "" {
		needs.WorkersFolder = filepath.Join(state, "worktrees")
	}
	return needs
}

// openWorker opens a session of the work branch with these tools.
func (r *root) openWorker(ctx context.Context, o work.Opening, tools []engines.ToolServer) (work.Session, error) {
	resume, may := r.sessionOfWorker(o.Resume)
	if !may {
		return nil, &work.Failure{Text: "The worker's session is from before you forgot a memory, so it does not go on.", Gone: true}
	}
	revision := r.replayRevision()
	var s engines.Session
	mode, failure := o.Mode.ID, (*engines.Failure)(nil)
	if mode == "" {
		mode, failure = r.startModeOfWork(o.Engine.Engine)
	}
	account := cmp.Or(o.Account, r.accounts()[o.Engine.Engine]) // it keeps this one
	if failure == nil {
		s, failure = r.openSession(ctx, engines.Order{
			Engine: o.Engine.Engine, Account: account, Folder: o.Folder, Model: o.Engine.Model, Effort: o.Engine.Effort,
			Tools: tools, Env: o.Env, Mode: mode, Resume: resume,
		}, false, o.Say)
	}
	if failure != nil {
		return nil, &work.Failure{Text: failure.Text, Button: toWorkButton(failure.Button), Limit: toWorkLimit(failure.Limit), Gone: failure.Gone, AccountGone: failure.AccountGone}
	}
	return worker{s, o.Engine.Engine, account, revision, o.Role}, nil
}

// placed gives a task back its place in the project's tree. The windows do not carry it: it
// is nothing for a screen.
func (r *root) placed(t work.Task) work.Task {
	if t.ID == "" {
		return t
	}
	if strings.HasPrefix(t.ID, placePrefix) {
		t.Title = "" // the explanation in Tasks is not part of the order
		return t
	}
	all, _ := r.work.Tasks()
	runs, _ := r.work.SavedRuns()
	for _, k := range runs { // a task that is done anew after it left the list
		all = append(all, k.Task)
	}
	for _, saved := range all {
		if saved.ID == t.ID {
			t.Head, t.Reference = saved.Head, saved.Reference
			break
		}
	}
	return t
}

// worker is an open session of the work branch.
type worker struct {
	session engines.Session
	engine  string
	account string // the one it was opened with, or empty for the usual one
	// revision is what engines could be told when it was opened, see replayRevision.
	revision string
	role     work.Role
}

// conversationForWork is how a conversation goes on now, from its open session. It asks
// no session, see stepTitle.
func (r *root) conversationForWork(id string) (work.Conversation, bool) {
	r.talks.mu.Lock()
	t, open := r.talks.ofConversation[id]
	r.talks.mu.Unlock()
	if !open {
		return work.Conversation{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	mode := t.mode
	return work.Conversation{Engine: t.choice, Mode: modeForWork(t.modes, mode), Free: r.engines.ChangesFreely(t.choice.Engine, mode),
		EngineName: t.engineTitle, ModelName: t.modelTitle}, true
}

// modeOfOrder is the mode that a window sent with an order, by its ID; empty when it sent none.
func (r *root) modeOfOrder(engine, id string) work.Mode {
	if id == "" {
		return work.Mode{}
	}
	return modeForWork(r.modesOf(engine).List, id)
}

func modeForWork(all []engines.Mode, id string) work.Mode {
	for _, m := range all {
		if m.ID == id {
			return work.Mode{ID: id, Name: m.Name}
		}
	}
	return work.Mode{ID: id, Name: id}
}

// changedOnly leaves out the changes of one's own in which nothing is changed.
func changedOnly(all []work.Source) []work.Source {
	return slices.DeleteFunc(all, func(s work.Source) bool { return s.Empty })
}

// rulesOfWork are the limits for workers: the usual ones, and what was chosen instead.
func (r *root) rulesOfWork() work.Rules {
	now, _ := r.settings.Values() // with an error the usual ones count
	w, rules := now.Workers, work.UsualRules()
	for _, one := range []struct {
		chosen settings.Limit
		to     *int
	}{{w.AtOnce, &rules.AtOnce}, {w.Minutes, &rules.Minutes}, {w.Silent, &rules.Silent}} {
		if one.chosen.Chosen {
			*one.to = one.chosen.Most
		}
	}
	rules.PerEngine, rules.TestCommand = w.OfEngine, w.TestCommand
	return rules
}

// usualWorker is what a worker uses when the order names this engine, or none with "".
// What stays empty is left to the conversation.
func (r *root) usualWorker(engine string) work.EngineChoice {
	now, _ := r.settings.Values()
	return work.EngineChoice(now.Workers.For(engine))
}

// ownChanges finds one of the changes that no worker made, by the ID that the windows have.
func (r *root) ownChanges(ctx context.Context, id string) (work.Source, error) {
	conversation, _ := strings.CutPrefix(id, "since/") // of another ID there is no such moment
	all, err := r.ownSources(ctx, conversation)
	for _, s := range all {
		if ownID(s) == id {
			return s, nil
		}
	}
	return work.Source{}, cmp.Or(err, errors.New("These changes are not there any more."))
}

// ownSources are the changes that no worker made, with those since the last message of a
// conversation.
func (r *root) ownSources(ctx context.Context, conversation string) ([]work.Source, error) {
	return r.work.Sources(ctx, work.Source{Kind: "since", Key: conversation, Title: "Since the last message"})
}

func ownID(s work.Source) string { return s.Kind + "/" + s.Key }

func (r *root) reviewOwn(ctx context.Context, id string, c work.EngineChoice, mode work.Mode) <-chan work.Event {
	s, err := r.ownChanges(ctx, id)
	if err != nil {
		out := make(chan work.Event, 1)
		out <- work.Event{Kind: work.Failed, Text: err.Error()}
		close(out)
		return out
	}
	return r.job("review", "Review", "Review of “"+s.Title+"”", func() <-chan work.Event {
		return r.work.ReviewChanges(ctx, s, c, mode)
	})
}

func toWorkRecord(p project.Record) work.Record {
	return work.Record{Kind: p.Kind, Key: p.Key, Data: p.Bytes, Time: p.Time}
}

func toWorkEvent(e engines.Event) work.Event {
	if withdrawn(e) {
		return work.Event{Kind: work.Withdrawn, Question: work.Question{ID: e.Question.ID}}
	}
	switch e.Kind {
	case engines.KindText:
		return work.Event{Kind: work.TextPiece, Text: e.Text}
	case engines.KindThinking:
		return work.Event{Kind: work.Thinking, On: e.Thinking.On, Text: e.Thinking.Text}
	case engines.KindActivity:
		return work.Event{Kind: work.ActivityStep, Activity: work.Activity{
			ID: e.Activity.ID, Title: e.Activity.Title, State: toWorkState[e.Activity.State], Took: e.Activity.Took,
			Output: e.Activity.Output, Cut: e.Activity.Cut, Change: e.Activity.Change, Why: e.Activity.Why, Helper: e.Activity.Helper, Of: e.Activity.Of}}
	case engines.KindTodo:
		return work.Event{Kind: work.ToDo, Steps: convert(e.Todo, func(s engines.TodoStep) work.Step {
			return work.Step{Title: s.Text, State: toWorkState[s.State]}
		})}
	case engines.KindRetry:
		return work.Event{Kind: work.Progress, Text: e.Retry}
	case engines.KindQuiet:
		return work.Event{Kind: work.Progress, Text: quietWords(e.Quiet.Title)}
	case engines.KindQuestion:
		return work.Event{Kind: work.Asked, Question: work.Question{
			ID: e.Question.ID, Text: e.Question.Text, Reason: e.Question.Reason, Plan: e.Question.Plan,
			Choices: convert(e.Question.Choices, func(c engines.Choice) work.Choice { return work.Choice{ID: c.ID, Label: c.Label, No: c.No} })}}
	case engines.KindFinished:
		return work.Event{Kind: work.Finished, Facts: work.Facts{
			Engine: e.Finished.Engine, Model: e.Finished.Model,
			TokensIn: e.Finished.TokensIn, TokensOut: e.Finished.TokensOut, Duration: e.Finished.Duration}}
	}
	if e.Failed.Stopped {
		return work.Event{Kind: work.Finished, Stopped: true}
	}
	return work.Event{Kind: work.Failed, Text: e.Failed.Text, Button: toWorkButton(e.Failed.Button), Limit: toWorkLimit(e.Failed.Limit)}
}

var toWorkState = map[engines.State]work.ActivityState{
	engines.Started: work.ActivityStarted,
	engines.Done:    work.ActivityDone,
	engines.Broken:  work.ActivityFailed,
	engines.Waiting: work.ActivityWaits,
}

func toWorkLimit(l engines.LimitReached) *work.Limit {
	if !l.Reached {
		return nil
	}
	return &work.Limit{Until: l.Resets, Engine: l.Engine, Account: l.Account, Model: l.Model}
}

func toWorkButton(b *engines.Button) *work.Button {
	if b == nil {
		return nil
	}
	return &work.Button{Title: b.Label, Address: b.Page}
}
