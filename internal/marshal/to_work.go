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
		Titles: r.titlesOf,
		Known:  func(_ work.Role, task string) string { return r.knownFor(task) },
		Engines: func() []work.Named {
			var all []work.Named
			for _, e := range r.usable() {
				if e.Found {
					all = append(all, work.Named{ID: e.Name, Name: e.Title})
				}
			}
			return all
		},
		Happened: r.noteOrdered,
		Awake:    state == "", // a trial has a state folder of its own and starts no program for this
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
				var s engines.Session
				mode, failure := o.Mode.ID, (*engines.Failure)(nil)
				if mode == "" {
					mode, failure = r.startModeOfWork(o.Engine.Engine)
				}
				if failure == nil {
					s, failure = r.openSession(ctx, engines.Order{
						Engine: o.Engine.Engine, Folder: o.Folder, Model: o.Engine.Model, Effort: o.Engine.Effort,
						Tools: r.workTools(o.Folder), Env: o.Env, Mode: mode, Resume: o.Resume,
					}, false, o.Say)
				}
				if failure != nil {
					return nil, &work.Failure{Text: failure.Text, Button: toWorkButton(failure.Button), Limit: toWorkLimit(failure.Limit), Gone: failure.Gone}
				}
				return s, nil
			},
			Mode: func(s work.Session) work.Mode {
				now := r.engines.Modes(s.(engines.Session))
				for _, m := range now.List {
					if m.ID == now.Now {
						return work.Mode{ID: m.ID, Name: m.Name}
					}
				}
				return work.Mode{ID: now.Now, Name: now.Now}
			},
			Key: func(s work.Session) string { return r.engines.EngineID(s.(engines.Session)) },
			Send: func(ctx context.Context, s work.Session, m work.Message) <-chan work.Event {
				return relay(r.engines.Send(ctx, s.(engines.Session), engines.Message{
					Text: m.Text, Steps: true,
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

// conversationForWork is how a conversation goes on now, from its open session. It does
// not call the engines, see stepTitle.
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
	return work.Conversation{Engine: t.choice, Mode: modeForWork(t.modes, mode), Free: freeMode[t.choice.Engine+" "+mode],
		EngineName: t.engineTitle, ModelName: t.modelTitle}, true
}

// freeMode are the modes in which an engine changes files without asking. Whatever is not
// here counts as one that asks. Those of the played engine are of its script walk.play.
var freeMode = map[string]bool{
	"claude acceptEdits": true, "claude auto": true, "claude bypassPermissions": true,
	"codex workspace-write": true, "codex agent": true, "codex agent-full-access": true,
	"antigravity accept-edits": true, "antigravity auto": true,
	"played edits": true, "played worker": true, "played free": true,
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

func (r *root) reviewOwn(ctx context.Context, id string, c work.EngineChoice) <-chan work.Event {
	s, err := r.ownChanges(ctx, id)
	if err != nil {
		out := make(chan work.Event, 1)
		out <- work.Event{Kind: work.Failed, Text: err.Error()}
		close(out)
		return out
	}
	return noted(r, "review", "Review", "Review of “"+s.Title+"”", r.work.ReviewChanges(ctx, s, "", c), endOfWork)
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
			ID: e.Activity.ID, Title: e.Activity.Title, State: toWorkState[e.Activity.State], Took: e.Activity.Took,
			Output: e.Activity.Output, Cut: e.Activity.Cut, Why: e.Activity.Why, Helper: e.Activity.Helper, Of: e.Activity.Of}}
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
