package marshal

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// workOfTerminal is what the functions need in the terminal window, answered
// by the work branch.
func (r *root) workOfTerminal() terminal.Work {
	return terminal.Work{
		Functions: func(ctx context.Context) []terminal.Function {
			return convert(r.work.Functions(ctx), func(f work.Function) terminal.Function {
				out := terminal.Function{ID: f.ID, Name: f.Name, Does: f.Does, Ready: f.Ready, Why: f.Why}
				if p := f.Prepare; p != nil {
					out.Prepare, out.NeedsIdentity = &terminal.Preparation{Button: p.Button, Does: p.Does}, p.NeedsIdentity
				}
				if out.NeedsIdentity {
					out.GitNames = convert(r.namesForGit(), func(n nameForGit) terminal.QuestionChoice {
						return terminal.QuestionChoice{ID: n.id, Label: n.label()}
					})
				}
				return out
			})
		},
		Prepare:             r.work.Prepare,
		PrepareAs:           r.prepareAs,
		PrepareWithIdentity: r.work.PrepareAs,
		Plan: func(ctx context.Context, text string, files []terminal.File, c terminal.Choice) <-chan terminal.Event {
			return r.ofTerminal(r.plan(r.untilClosed(ctx), work.PlanOrder{Text: text, Engine: fromTerminalChoice(c), Mode: r.modeOfOrder(c.EngineID, c.Permission),
				Files: convert(files, func(f terminal.File) work.File { return work.File{Path: f.Path, Name: f.Name} })}))
		},
		Tasks: func() ([]terminal.Task, error) {
			all, err := r.tasksWithOrders()
			// This window offers Build at everything it lists, so what is merged stays out.
			all = slices.DeleteFunc(all, func(p work.Planned) bool { return p.State == work.TaskDone })
			return convert(all, func(p work.Planned) terminal.Task { return toTerminalTask(p.Task) }), err
		},
		TasksText: r.work.TasksText,
		SaveTasks: func(text, revision string) ([]terminal.Task, error) {
			all, err := r.work.SaveTasksText(text, revision)
			return convert(all, toTerminalTask), err
		},
		Build: func(ctx context.Context, t terminal.Task, c terminal.Choice) <-chan terminal.Event {
			return r.ofTerminal(r.build(r.untilClosed(ctx), work.BuildOrder{Origin: "terminal", Task: r.placed(work.Task{ID: t.ID, Title: t.Title, Do: t.Do, Done: t.Done}), Engine: fromTerminalChoice(c), Mode: r.modeOfOrder(c.EngineID, c.Permission)}))
		},
		Review: func(ctx context.Context, run string, c terminal.Choice) <-chan terminal.Event {
			return r.ofTerminal(r.review(r.untilClosed(ctx), work.ReviewOrder{Run: run, Engine: fromTerminalChoice(c), Mode: r.modeOfOrder(c.EngineID, c.Permission)}))
		},
		Runs: func() ([]terminal.Run, error) {
			connects := r.connects()
			all, err := r.work.Runs()
			return convert(all, func(k work.Run) terminal.Run {
				out := toTerminalRun(r.alsoNeeds(k))
				out.TreeCheck = toTerminalTreeCheck(r.checkOf(k))
				out.CanUndoJoin = k.CanUndoJoin
				id, text, writes := connectionOf(k, connects)
				if out.Joining = writes; id != "" {
					out.Connections = []terminal.TreeJoin{{ID: id, Text: text}}
				}
				return out
			}), err
		},
		Watch: func(ctx context.Context, run string) (<-chan terminal.Event, bool) {
			events, runs := r.work.Watch(ctx, run)
			if !runs {
				return nil, false
			}
			return r.toTerminalWork(ctx, events), true
		},
		Diff: func(ctx context.Context, run string) (terminal.Diff, error) {
			d, err := r.work.Diff(ctx, run)
			return toTerminalDiff(d), err
		},
		Accept: func(ctx context.Context, run, decision, conversation string) (terminal.Delivery, error) {
			d, err := r.accept(ctx, run, decision, conversation)
			return toTerminalDelivery(d), err
		},
		FixAgain: func(_ context.Context, run, decision, words string) error { return r.fixBeside(run, decision, words) },
		AcceptPast: func(ctx context.Context, run, decision, conversation string, files []string, aside bool) (terminal.Delivery, string, error) {
			d, said, err := r.acceptPast(ctx, run, decision, conversation, files, aside)
			return toTerminalDelivery(d), said, err
		},
		Decline: func(ctx context.Context, run, decision string) (terminal.Delivery, error) {
			d, err := r.decline(ctx, run, decision)
			out := toTerminalDelivery(d)
			if err == nil {
				out.Note = r.savedRun(run).Folder
			}
			return out, err
		},
		Usual: func(what string) terminal.Choice {
			if what != "build" { // the setting speaks of workers
				return terminal.Choice{}
			}
			w := r.usualWorker("")
			return terminal.Choice{EngineID: w.Engine, ModelID: w.Model, Effort: w.Effort}
		},
		// What a reviewer found stands in the words already.
		Return: func(ctx context.Context, run, words string, c terminal.Choice) <-chan terminal.Event {
			return r.ofTerminal(r.rework(r.untilClosed(ctx), work.ReworkOrder{Run: run, Note: words, Engine: fromTerminalChoice(c), Mode: r.modeOfOrder(c.EngineID, c.Permission)}))
		},
		GoOn: func(ctx context.Context, run string, c terminal.Choice) <-chan terminal.Event {
			return r.ofTerminal(r.rework(r.untilClosed(ctx), work.ReworkOrder{Run: run, Engine: fromTerminalChoice(c), Mode: r.modeOfOrder(c.EngineID, c.Permission)}))
		},
		GoOnAt: func(ctx context.Context, run string, at time.Time) <-chan terminal.Event {
			return r.ofTerminal(r.rework(r.untilClosed(ctx), work.ReworkOrder{Run: run, NotBefore: at}))
		},
		Accounts: func(run string) []terminal.Account {
			k := r.runNamed(run)
			engine := k.Ordered.Engine
			if r.off(engine) {
				return nil
			}
			return convert(r.engines.WithRoom(engine, cmp.Or(k.Account, r.accountOf(engine).ID)), func(a engines.Account) terminal.Account {
				return terminal.Account{ID: a.ID, Name: cmp.Or(a.Email, a.Name)}
			})
		},
		GoOnWith: func(ctx context.Context, run, account string) <-chan terminal.Event {
			return r.ofTerminal(r.rework(r.untilClosed(ctx), work.ReworkOrder{Run: run, Account: account}))
		},
		Mend: func(ctx context.Context, run string, c terminal.Choice) <-chan terminal.Event {
			return r.ofTerminal(r.rework(r.untilClosed(ctx), work.ReworkOrder{Run: run, Solve: true, Engine: fromTerminalChoice(c), Mode: r.modeOfOrder(c.EngineID, c.Permission)}))
		},
		Tell:      func(_ context.Context, run, words string) error { return r.work.Say(run, words, true) },
		SendAgain: r.work.SendAgain,
		Pause:     r.work.Pause,
		Resume:    r.work.Resume,
		PauseAll:  r.work.PauseAll,
		ResumeAll: r.work.ResumeAll,
		Reopen: func(ctx context.Context, run, words string) <-chan terminal.Event {
			return r.ofTerminal(r.reopen(r.untilClosed(ctx), run, words))
		},
		LetFinish: func(run string) error { return r.work.Talk(run, false) },
		Replan: func(ctx context.Context, words string, c terminal.Choice) <-chan terminal.Event {
			return r.ofTerminal(r.replan(r.untilClosed(ctx), work.PlanOrder{Text: words, Engine: fromTerminalChoice(c), Mode: r.modeOfOrder(c.EngineID, c.Permission)}))
		},
		RemoveTask: r.dropOrder,
		Arranged: func() ([]terminal.Arrangement, error) {
			all, err := r.work.TaskList()
			return convert(all, func(p work.Planned) terminal.Arrangement {
				return terminal.Arrangement{Task: p.Task.ID, After: p.After, Files: p.Files, Shares: p.Shares, Claimed: p.Claimed}
			}), err
		},
		Arrange: r.work.Arrange,
		Sources: func(ctx context.Context) ([]terminal.Source, error) {
			all, err := r.work.Sources(ctx)
			return convert(changedOnly(all), func(s work.Source) terminal.Source {
				return terminal.Source{ID: ownID(s), Name: s.Title, Note: ownNote(s)}
			}), err
		},
		Changes: func(ctx context.Context, id string) (terminal.Diff, error) {
			s, err := r.ownChanges(ctx, id)
			if err != nil {
				return terminal.Diff{}, err
			}
			d, err := r.work.Changes(ctx, s)
			return toTerminalDiff(d), err
		},
		ReviewChanges: func(ctx context.Context, id string, c terminal.Choice) <-chan terminal.Event {
			return r.ofTerminal(r.reviewOwn(r.untilClosed(ctx), id, fromTerminalChoice(c), r.modeOfOrder(c.EngineID, c.Permission)))
		},
		OwnReviews: func() ([]terminal.OwnReview, error) {
			all, err := r.work.ReviewsOfChanges()
			return convert(all, func(v work.ReviewedChanges) terminal.OwnReview {
				return terminal.OwnReview{ID: ownID(v.Source), Name: v.Source.Title, Review: *toTerminalReview(&v.Review)}
			}), err
		},
		Advice: func() (terminal.Advice, error) {
			a, err := r.work.Advice()
			return terminal.Advice(a), err
		},
		Jobs: func() []terminal.WorkJob {
			return convert(r.work.Jobs(), func(j work.Job) terminal.WorkJob {
				out := terminal.WorkJob{ID: j.ID, What: j.What, Run: j.Run, Title: j.Title, Started: j.Started,
					With: terminal.Choice{EngineID: j.With.Engine, ModelID: j.With.Model, Effort: j.With.Effort},
					Mode: terminal.Permission{ID: j.Mode.ID, Name: j.Mode.Name}, Waits: j.Waits, Paused: j.Paused}
				if j.Question != nil {
					out.Asks = j.Question.ID
				}
				return out
			})
		},
		Check: func(ctx context.Context, run string) <-chan terminal.Event {
			return r.ofTerminal(r.check(r.untilClosed(ctx), run))
		},
		LastCheck: func() (*terminal.TestRun, error) {
			c, err := r.work.LastCheck()
			return toTerminalCheckRun(c), err
		},
		CheckCommand: r.work.CheckCommand,
		Goal: func() (terminal.Goal, error) {
			g, err := r.work.Goal()
			return terminal.Goal{Orders: g.Orders, Requirements: g.Requirements, Design: g.Design, Review: toTerminalReview(g.Review)}, err
		},
		SaveNotes:  r.work.SaveNotes,
		ForgetGoal: r.work.ForgetGoal,
		Design: func(ctx context.Context, text string, files []terminal.File, c terminal.Choice) <-chan terminal.Event {
			return r.ofTerminal(r.design(r.untilClosed(ctx), work.PlanOrder{Text: text, Engine: fromTerminalChoice(c), Mode: r.modeOfOrder(c.EngineID, c.Permission),
				Files: convert(files, func(f terminal.File) work.File { return work.File{Path: f.Path, Name: f.Name} })}))
		},
		ReviewPlan: func(ctx context.Context, c terminal.Choice) <-chan terminal.Event {
			return r.ofTerminal(r.reviewPlan(r.untilClosed(ctx), fromTerminalChoice(c), r.modeOfOrder(c.EngineID, c.Permission)))
		},
		Leftovers: func(ctx context.Context) ([]terminal.Leftover, error) {
			all, err := r.work.Leftovers(ctx)
			return convert(all, func(l work.Leftover) terminal.Leftover {
				return terminal.Leftover{ID: l.ID, Title: l.Title, State: toTerminalRunState[l.State], Ended: l.Ended, Folder: l.Folder, Size: l.Size,
					Branch: l.Branch, Merged: l.Merged, Commits: l.Commits, Older: l.Older}
			}), err
		},
		RemoveLeftovers: func(ctx context.Context, ids []string, branches, lose bool) (terminal.Removed, error) {
			gone, err := r.work.RemoveLeftovers(ctx, ids, branches, lose)
			return terminal.Removed(gone), err
		},
		Branches: func(ctx context.Context) ([]terminal.Branch, error) {
			all, err := r.work.Branches(ctx)
			return convert(all, func(b work.Branch) terminal.Branch { return terminal.Branch(b) }), err
		},
		BranchesHeld: r.work.BranchesHeld,
		BranchChanges: func(ctx context.Context, branch string) (terminal.Diff, error) {
			d, err := r.work.BranchChanges(ctx, branch)
			return toTerminalDiff(d), err
		},
		Bring: func(ctx context.Context, branch string) error {
			_, err := delivers(r, func() (work.Run, error) { return r.work.Bring(ctx, branch) })
			return err
		},
		StopJob: r.work.Stop,
		AnswerJob: func(job, question, choice string) error {
			return r.answeredIn(&r.inTerminal, job, question, choice, func() error { return r.answerJob(job, question, choice) })
		},
		AnswerJobWith: func(job, question, choice string, with terminal.Choice) error {
			return r.answeredIn(&r.inTerminal, job, question, choice, func() error {
				return r.answerJobWith(job, question, choice, fromTerminalChoice(with), r.modeOfOrder(with.EngineID, with.Permission))
			})
		},
	}
}

// begunInTerminal are the IDs of the jobs that the terminal window began. Only the root
// knows of both windows, and the page follows by itself only what no window has shown.
type begunInTerminal struct {
	window atomic.Pointer[context.Context] // the life of the window that is open, or nil

	mu  sync.Mutex
	ids map[string]bool
}

func (b *begunInTerminal) add(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ids == nil {
		b.ids = map[string]bool{}
	}
	b.ids[id] = true
}

func (b *begunInTerminal) has(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ids[id]
}

// untilClosed is the life of a job that the terminal window begins. It ends with ctx, but when
// the whole window is left, the work branch is told first that Marshal closes: the user did
// not stop that job. The window's own life ends before those of its jobs do.
func (r *root) untilClosed(ctx context.Context) context.Context {
	job, end := context.WithCancel(context.WithoutCancel(ctx))
	context.AfterFunc(ctx, func() {
		if window := r.begun.window.Load(); window != nil && (*window).Err() != nil {
			r.closingWork()
		}
		end()
	})
	return job
}

// ofTerminal converts the events of a job that the terminal window begins.
func (r *root) ofTerminal(in <-chan work.Event) <-chan terminal.Event {
	return r.toTerminalWork(context.Background(), relay(in, func(e work.Event) work.Event {
		r.begun.add(e.Job)
		return e
	}))
}

func toTerminalTask(t work.Task) terminal.Task {
	return terminal.Task{ID: t.ID, Title: t.Title, Do: t.Do, Done: t.Done}
}

func toTerminalDiff(d work.Diff) terminal.Diff {
	return terminal.Diff{Files: convert(d.Files, func(c work.Changed) terminal.Changed {
		return terminal.Changed{Path: c.Path, Was: c.Was, Change: c.Change, Added: c.Added, Removed: c.Removed, Binary: c.Binary,
			Lines: convert(c.Lines, func(l work.Line) terminal.DiffLine { return terminal.DiffLine(l) })}
	})}
}

func toTerminalRun(k work.Run) terminal.Run {
	out := terminal.Run{
		ID: k.ID, Conversation: k.Conversation, Decision: k.Decision, Task: toTerminalTask(k.Task), Engine: k.Engine, Model: k.Model, State: toTerminalRunState[k.State], Why: k.Why,
		Button: toTerminalWorkButton(k.Button), Started: k.Started, Ended: k.Ended, Branch: k.Branch, Into: k.Into, Report: k.Report,
		Effort: k.Effort, TokensIn: int(k.TokensIn), TokensOut: int(k.TokensOut), Files: k.Files, Added: k.Added, Removed: k.Removed,
		Conflict: len(k.Conflict) > 0, Empty: k.Empty, GoneOn: k.Newer != "", Next: k.Newer, From: k.From, Settled: (k.Limit != nil || k.AccountGone) && k.Wants == "", CutOff: k.Wants == work.WantsCut, Warning: k.Waits,
		Mode: terminal.Permission{ID: k.Mode.ID, Name: k.Mode.Name}, ReviewWhy: k.ReviewWhy,
		AccountGone: k.AccountGone, InTheWay: k.InTheWay, Asks: k.Asks, Paused: k.Paused, Still: !k.Still.IsZero(), Open: k.Talk, Reviewing: k.Reviewing, Reopens: k.Reopens,
	}
	out.Dropped = convert(k.Dropped, func(d work.Dropped) terminal.Dropped { return terminal.Dropped(d) })
	out.Check, out.Review, out.Limit = toTerminalCheckRun(k.Check), toTerminalReview(k.Review), toTerminalLimit(k.Limit)
	if c := k.Connected; c != nil && c.Said != "" && k.State == work.RunFinished {
		who := "The engine that connected it says:"
		if c.Failed != "" {
			who = "The engine that was to connect it says:"
		}
		out.Why = strings.TrimSpace(out.Why + "\n" + who + "\n" + c.Said)
	}
	if !k.Still.IsZero() {
		out.Warning = "Nothing has come from it since " + k.Still.Local().Format("15:04:05") + ". The engine or the network may be slow."
	}
	if k.Silent {
		out.Warning = "It has said nothing for a long time."
	}
	return out
}

func toTerminalLimit(l *work.Limit) *terminal.UsedUp {
	if l == nil {
		return nil
	}
	return &terminal.UsedUp{Until: l.Until, Engine: l.Engine, Model: l.Model}
}

func toTerminalCheckRun(c *work.Check) *terminal.TestRun {
	if c == nil {
		return nil
	}
	return &terminal.TestRun{Command: c.Command, State: string(c.State), Why: c.Why, Output: c.Output, At: c.At, Took: c.Took}
}

func toTerminalReview(v *work.Review) *terminal.Review {
	if v == nil {
		return nil
	}
	return &terminal.Review{Engine: v.Engine, Model: v.Model, At: v.At,
		Findings: convert(v.Findings, func(f work.Finding) terminal.Finding { return terminal.Finding(f) })}
}

func fromTerminalChoice(c terminal.Choice) work.EngineChoice {
	return work.EngineChoice{Engine: c.EngineID, Model: c.ModelID, Effort: c.Effort}
}

func toTerminalWorkButton(b *work.Button) *terminal.Button {
	if b == nil {
		return nil
	}
	return &terminal.Button{Title: b.Title, Does: b.Address}
}

func (r *root) toTerminalWorkEvent(e work.Event) terminal.Event {
	if placeEnded(e) {
		return terminal.Event{Kind: terminal.Finished, Job: e.Job, Text: e.Text, Stopped: true, EndedByMarshal: e.Text == closedPlace}
	}
	out := terminal.Event{Kind: toTerminalWorkKind[e.Kind], Job: e.Job, Text: e.Text, On: e.On, Stopped: e.Stopped, EndedByMarshal: e.Closed, AccountGone: e.AccountGone, Button: toTerminalWorkButton(e.Button), Limit: toTerminalLimit(e.Limit),
		Facts: terminal.Facts{Engine: e.Facts.Engine, Model: e.Facts.Model, TokensIn: int(e.Facts.TokensIn), TokensOut: int(e.Facts.TokensOut), Took: e.Facts.Duration}}
	switch e.Kind {
	case work.ModeIs:
		out.Permission = e.Mode.ID
	case work.ActivityStep:
		out.StepID, out.Title, out.State, out.Output = e.Activity.ID, e.Activity.Title, toTerminalWorkState[e.Activity.State], outputWith(e.Activity.Output, e.Activity.Why)
		out.Took, out.Change = e.Activity.Took, e.Activity.Change
	case work.ToDo, work.Helpers:
		out.Steps = convert(e.Steps, func(s work.Step) terminal.ToDoStep {
			return terminal.ToDoStep{Text: s.Title, State: toTerminalWorkState[s.State]} // one that waits has none
		})
	case work.Asked:
		out.QuestionID, out.Text, out.Plan, out.Reason = e.Question.ID, e.Question.Text, e.Question.Plan, e.Question.Reason
		out.At = e.Question.At
		out.Choices = convert(e.Question.Choices, func(c work.Choice) terminal.QuestionChoice {
			return terminal.QuestionChoice(c)
		})
		if e.Question.ID == "start-"+e.Job { // whether a worker may start; its settings can be changed on the card
			at := slices.IndexFunc(e.Question.Choices, func(c work.Choice) bool { return !c.No })
			for _, j := range r.work.Jobs() {
				if j.ID == e.Job && at >= 0 {
					out.StartID = e.Question.Choices[at].ID
					out.StartWith = terminal.Choice{EngineID: j.With.Engine, ModelID: j.With.Model, Effort: j.With.Effort, Permission: j.Mode.ID}
				}
			}
		}
	case work.Withdrawn:
		out.QuestionID, out.Withdrawn = e.Question.ID, true
	}
	return out
}

var (
	toTerminalRunState = map[work.RunState]terminal.RunState{
		work.Running:     terminal.RunRunning,
		work.RunFinished: terminal.RunFinished,
		work.RunStopped:  terminal.RunStopped,
		work.RunFailed:   terminal.RunFailed,
		work.RunAccepted: terminal.RunAccepted,
		work.RunDeclined: terminal.RunDeclined,
	}
	toTerminalWorkKind = map[work.EventKind]terminal.EventKind{
		work.TextPiece:    terminal.TextPiece,
		work.Thinking:     terminal.Thinking,
		work.ActivityStep: terminal.Activity,
		work.Asked:        terminal.Question,
		work.Withdrawn:    terminal.Question,
		work.Progress:     terminal.Progress,
		work.ModeIs:       terminal.PermissionChanged,
		work.ToDo:         terminal.ToDo,
		work.Helpers:      terminal.Helpers,
		work.Finished:     terminal.Finished,
		work.Failed:       terminal.Failed,
	}
	toTerminalWorkState = map[work.ActivityState]terminal.ActivityState{
		work.ActivityStarted: terminal.ActivityStarted,
		work.ActivityDone:    terminal.ActivityDone,
		work.ActivityFailed:  terminal.ActivityFailed,
	}
)

func toTerminalDelivery(d work.Delivery) terminal.Delivery {
	return terminal.Delivery{Branch: d.Branch, Into: d.Into}
}
