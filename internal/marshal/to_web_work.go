package marshal

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// workOfWeb is what Functions, Tasks and Reviews need in the Web window, answered
// by the work branch.
func (r *root) workOfWeb() web.WorkNeeds {
	return web.WorkNeeds{
		Functions: func(ctx context.Context) []web.Function {
			return convert(r.work.Functions(ctx), func(f work.Function) web.Function {
				out := web.Function{ID: f.ID, Name: f.Name, Does: f.Does, Ready: f.Ready, Why: f.Why}
				if p := f.Prepare; p != nil {
					out.Prepare = &web.Preparable{NeedsIdentity: p.NeedsIdentity, Button: p.Button, Does: p.Does}
				}
				return out
			})
		},
		Prepare:   r.work.Prepare,
		PrepareAs: r.work.PrepareAs,
		Plan: func(ctx context.Context, text string, files []web.WorkFile, with web.WorkWith) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.plan(ctx, work.PlanOrder{Text: text, Engine: fromWebWith(with), Mode: r.modeOfOrder(fromWebEngineID(with.Engine), with.Mode),
				Files: convert(files, fromWebWorkFile)}))
		},
		Tasks: func() ([]web.Task, error) {
			all, err := r.tasksWithOrders()
			return convert(all, toWebPlanned), err
		},
		TasksText: r.work.TasksText,
		SaveTasks: func(text, revision string) ([]web.Task, error) {
			all, err := r.work.SaveTasksText(text, revision)
			return convert(all, toWebTask), err
		},
		Build: func(ctx context.Context, t web.Task, with web.WorkWith) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.build(ctx, work.BuildOrder{Origin: "tasks", Task: r.placed(fromWebTask(t)), Engine: fromWebWith(with), Mode: r.modeOfOrder(fromWebEngineID(with.Engine), with.Mode)}))
		},
		Review: func(ctx context.Context, run string, with web.WorkWith) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.review(ctx, work.ReviewOrder{Run: run, Engine: fromWebWith(with), Mode: r.modeOfOrder(fromWebEngineID(with.Engine), with.Mode)}))
		},
		Runs: func() ([]web.Run, error) {
			connects := r.connects()
			all, err := r.work.Runs()
			return convert(all, func(k work.Run) web.Run {
				out := toWebRun(r.alsoNeeds(k))
				out.Accounts, out.Tree = r.accountsFor(k), toWebTreeCheck(r.checkOf(k))
				out.JoinID, out.Join, out.Joining = connectionOf(k, connects)
				out.CanUndoJoin, out.Unchanged = k.CanUndoJoin, unchanged(k, all)
				if k.Connected != nil {
					out.Connected = k.Connected.Said
				}
				out.Unbuilt = wouldNotBuild(k)
				return out
			}), err
		},
		Watch: func(ctx context.Context, run string) (<-chan web.WorkEvent, bool) {
			events, runs := r.work.Watch(ctx, run)
			if !runs {
				return nil, false
			}
			return r.toWebWork(ctx, events), true
		},
		Diff: func(ctx context.Context, run string) (web.Diff, error) {
			d, err := r.work.Diff(ctx, run)
			return toWebDiff(d), err
		},
		Accept: func(ctx context.Context, run, conversation, decision string) (web.Delivery, error) {
			d, err := r.accept(ctx, run, decision, conversation)
			if files := r.runNamed(run).InTheWay; err != nil && d.Into == "" && len(files) > 0 {
				err = &web.WorkInTheWay{Files: files, Text: err.Error()}
			}
			return toWebDelivery(d), err
		},
		Settle: func(ctx context.Context, run, decision string, files []string, aside bool) (string, error) {
			return r.settle(ctx, run, decision, files, aside)
		},
		Decline: func(ctx context.Context, run, decision string) (web.Delivery, error) {
			d, err := r.decline(ctx, run, decision)
			out := toWebDelivery(d)
			if err == nil {
				out.Note = r.savedRun(run).Folder
			}
			return out, err
		},
		GoOn: func(ctx context.Context, run, note string, with web.WorkWith) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.rework(ctx, work.ReworkOrder{Run: run, Note: note, Engine: fromWebWith(with), Mode: r.modeOfOrder(fromWebEngineID(with.Engine), with.Mode), Account: with.Account, Solve: r.conflicts(run)}))
		},
		FixTree: func(ctx context.Context, run, decision, note string) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.fixAgain(ctx, run, decision, note))
		},
		GoOnAfter: func(ctx context.Context, run, note string, with web.WorkWith, at time.Time) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.rework(ctx, work.ReworkOrder{Run: run, Note: note, Engine: fromWebWith(with), Mode: r.modeOfOrder(fromWebEngineID(with.Engine), with.Mode), Solve: r.conflicts(run), NotBefore: at}))
		},
		TellJob: func(job, text string) error { return r.work.Say(job, text, true) }, // the windows say that the worker has it
		ChangePlan: func(ctx context.Context, comment string, with web.WorkWith) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.replan(ctx, work.PlanOrder{Text: comment, Engine: fromWebWith(with), Mode: r.modeOfOrder(fromWebEngineID(with.Engine), with.Mode)}))
		},
		RemoveTask: r.dropOrder,
		Arrange:    r.work.Arrange,
		OwnIn: func(ctx context.Context, conversation string) ([]web.OwnChanges, error) {
			all, err := r.ownSources(ctx, conversation)
			return convert(changedOnly(all), func(s work.Source) web.OwnChanges {
				return web.OwnChanges{ID: ownID(s), Name: s.Title, About: ownNote(s)}
			}), err
		},
		OwnDiff: func(ctx context.Context, id string) (web.Diff, error) {
			s, err := r.ownChanges(ctx, id)
			if err != nil {
				return web.Diff{}, err
			}
			d, err := r.work.Changes(ctx, s)
			return toWebDiff(d), err
		},
		ReviewOwn: func(ctx context.Context, id string, with web.WorkWith) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.reviewOwn(ctx, id, fromWebWith(with), r.modeOfOrder(fromWebEngineID(with.Engine), with.Mode)))
		},
		OwnReviews: func() ([]web.OwnReview, error) {
			all, err := r.work.ReviewsOfChanges()
			return convert(all, func(v work.ReviewedChanges) web.OwnReview {
				return web.OwnReview{ID: ownID(v.Source), Name: v.Source.Title, Review: *toWebReview(&v.Review)}
			}), err
		},
		DefaultFor: func(what string) web.WorkWith {
			if what != "build" { // the setting speaks of workers
				return web.WorkWith{}
			}
			w := r.usualWorker("")
			return web.WorkWith{Engine: toWebEngineID(w.Engine), Model: w.Model, Effort: w.Effort}
		},
		Drift: r.drift,
		Jobs: func() []web.WorkJob {
			return convert(r.work.Jobs(), func(j work.Job) web.WorkJob {
				out := toWebJob(j)
				out.Chat = out.Chat || r.begun.has(j.ID) // the page follows it then
				return out
			})
		},
		Check: func(ctx context.Context, run string) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.check(ctx, run))
		},
		LastCheck: func() (*web.WorkCheck, error) {
			c, err := r.work.LastCheck()
			return toWebCheck(c), err
		},
		CheckCommand: r.work.CheckCommand,
		Steps: func(run string) ([]web.WorkEvent, error) {
			all, err := r.work.Steps(run)
			return convert(all, toWebWorkEvent), err
		},
		StopAll: r.work.StopAll,
		AddTask: func(t web.Task) error {
			_, err := r.work.AddTask(fromWebTask(t))
			return err
		},
		ChangeTask: func(t web.Task) error { return r.work.ChangeTask(r.placed(fromWebTask(t))) },
		Talk:       r.work.Talk,
		Pause: func(run string, on bool) error {
			if on {
				return r.work.Pause(run)
			}
			return r.work.Resume(run)
		},
		SendAgain: r.work.SendAgain,
		PauseAll: func(on bool) int {
			if on {
				return r.work.PauseAll()
			}
			return r.work.ResumeAll()
		},
		Reopen: func(ctx context.Context, run, note string) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.reopen(ctx, run, note))
		},
		Advice: func() (web.WorkAdvice, error) {
			a, err := r.work.Advice()
			return web.WorkAdvice{Engine: toWebEngineID(a.Engine), EngineWhy: a.EngineWhy, Minutes: a.Minutes, MinutesWhy: a.MinutesWhy}, err
		},
		Goal: func() (web.WorkGoal, error) {
			g, err := r.work.Goal()
			return web.WorkGoal{Orders: g.Orders, Requirements: g.Requirements, Design: g.Design, DesignFor: g.DesignFor, Review: toWebReview(g.Review)}, err
		},
		SaveNotes:  r.work.SaveNotes,
		ForgetGoal: r.work.ForgetGoal,
		Design: func(ctx context.Context, text string, files []web.WorkFile, with web.WorkWith) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.design(ctx, work.PlanOrder{Text: text, Engine: fromWebWith(with), Mode: r.modeOfOrder(fromWebEngineID(with.Engine), with.Mode), Files: convert(files, fromWebWorkFile)}))
		},
		ReviewPlan: func(ctx context.Context, with web.WorkWith) <-chan web.WorkEvent {
			return r.toWebWork(context.Background(), r.reviewPlan(ctx, fromWebWith(with), r.modeOfOrder(fromWebEngineID(with.Engine), with.Mode)))
		},
		Leftovers: func(ctx context.Context) ([]web.Leftover, error) {
			all, err := r.work.Leftovers(ctx)
			return convert(all, func(l work.Leftover) web.Leftover {
				return web.Leftover{ID: l.ID, Title: l.Title, State: toWebRunState[l.State], Ended: l.Ended, Folder: l.Folder, Size: l.Size,
					Branch: l.Branch, Merged: l.Merged, Commits: l.Commits, Older: l.Older}
			}), err
		},
		RemoveLeftovers: func(ctx context.Context, ids []string, branches, lose bool) (web.LeftoversRemoved, error) {
			gone, err := r.work.RemoveLeftovers(ctx, ids, branches, lose)
			return web.LeftoversRemoved(gone), err
		},
		Branches: func(ctx context.Context) ([]web.WorkBranch, error) {
			all, err := r.work.Branches(ctx)
			return convert(all, func(b work.Branch) web.WorkBranch { return web.WorkBranch(b) }), err
		},
		BranchesHeld: r.work.BranchesHeld,
		Bring: func(ctx context.Context, branch string) error {
			_, err := delivers(r, func() (work.Run, error) { return r.work.Bring(ctx, branch) })
			return err
		},
		JoinBranch: func(_ context.Context, run, join, decision string, connect bool) error {
			return r.joinBranch(run, decision, join, connect)
		},
		UndoJoin: func(_ context.Context, run, decision string) error { return r.undoJoin(run, decision) },
		StopJob:  r.work.Stop,
		AnswerJob: func(job, question, choice string) error {
			return r.answeredIn(&r.onPage, job, question, choice, func() error { return r.answerJob(job, question, choice) })
		},
		AnswerJobWith: func(job, question, choice string, with web.WorkWith) error {
			return r.answeredIn(&r.onPage, job, question, choice, func() error {
				return r.answerJobWith(job, question, choice, fromWebWith(with), r.modeOfOrder(fromWebEngineID(with.Engine), with.Mode))
			})
		},
	}
}

// drift compares the work of a run with the accepted map. It is false when there is
// nothing to compare.
func (r *root) drift(ctx context.Context, run string) ([]web.Departure, bool, error) {
	all, err := r.work.SavedRuns()
	at := slices.IndexFunc(all, func(k work.Run) bool { return k.ID == run })
	if err != nil || r.mapped == nil || at < 0 || all[at].Commit == "" || all[at].Empty { // no work to compare
		return nil, false, err
	}
	maps, err := r.mapped.History()
	if err != nil || !slices.ContainsFunc(maps, func(m architecture.Revision) bool { return m.Accepted }) {
		return nil, false, err
	}
	report, err := r.mapped.ConformSince(ctx, all[at].Base, all[at].Commit)
	return convert(report.Findings, func(f architecture.Finding) web.Departure {
		return web.Departure{Place: cmp.Or(f.File, f.Part, f.Line), Text: f.Text, Unknown: f.Unknown}
	}), err == nil, err
}

func fromWebWorkFile(f web.WorkFile) work.File { return work.File(f) }

func toWebJob(j work.Job) web.WorkJob {
	out := web.WorkJob{ID: j.ID, What: j.What, Run: j.Run, Title: j.Title, Chat: j.Chat, Started: j.Started,
		With: web.WorkWith{Engine: toWebEngineID(j.With.Engine), Model: j.With.Model, Effort: j.With.Effort, Mode: j.Mode.ID}}
	if j.Question != nil {
		q := toWebWorkQuestion(*j.Question)
		out.Question = &q
	}
	return out
}

func toWebCheck(c *work.Check) *web.WorkCheck {
	if c == nil {
		return nil
	}
	return &web.WorkCheck{Command: c.Command, State: toWebCheckState[c.State], Why: c.Why, Output: c.Output, At: c.At, Took: c.Took}
}

func toWebReview(v *work.Review) *web.Review {
	if v == nil {
		return nil
	}
	return &web.Review{Engine: toWebEngineID(cmp.Or(v.EngineID, v.Engine)), Model: v.Model, At: v.At,
		Findings: convert(v.Findings, func(f work.Finding) web.WorkFinding { return web.WorkFinding(f) })}
}

func fromWebWith(w web.WorkWith) work.EngineChoice {
	return work.EngineChoice{Engine: fromWebEngineID(w.Engine), Model: w.Model, Effort: w.Effort}
}

func fromWebTask(t web.Task) work.Task {
	return work.Task{ID: t.ID, Title: t.Title, Do: t.Do, Done: t.Done}
}

func toWebTask(t work.Task) web.Task {
	return web.Task{ID: t.ID, Title: t.Title, Do: t.Do, Done: t.Done}
}

func toWebPlanned(p work.Planned) web.Task {
	out := toWebTask(p.Task)
	out.After, out.Files, out.Shares, out.Claimed = p.After, p.Files, p.Shares, p.Claimed
	return out
}

func toWebDiff(d work.Diff) web.Diff {
	return web.Diff{Added: d.Added, Removed: d.Removed, Files: convert(d.Files, func(c work.Changed) web.Changed {
		return web.Changed{Path: c.Path, Was: c.Was, Change: c.Change, Added: c.Added, Removed: c.Removed, Binary: c.Binary,
			Lines: convert(c.Lines, func(l work.Line) web.WorkLine { return web.WorkLine(l) })}
	})}
}

// conflicts says whether the last merge of a run was refused for other changes at the
// same places. Then a worker that goes on brings them together.
func (r *root) conflicts(run string) bool {
	all, _ := r.work.SavedRuns()
	return slices.ContainsFunc(all, func(k work.Run) bool { return k.ID == run && len(k.Conflict) > 0 })
}

// ownNote is when a commit was made, and nothing for the others.
func ownNote(s work.Source) string {
	if s.At.IsZero() {
		return ""
	}
	return s.At.Local().Format("2 January, 15:04")
}

// accountsFor are the other accounts of its engine with which a run can go on that met a
// limit or whose account is gone.
func (r *root) accountsFor(k work.Run) []web.WorkAccount {
	engine := k.Ordered.Engine
	if k.Limit == nil && !k.AccountGone || r.off(engine) {
		return nil
	}
	return convert(r.engines.WithRoom(engine, cmp.Or(k.Account, r.accountOf(engine).ID)), func(a engines.Account) web.WorkAccount {
		return web.WorkAccount{ID: a.ID, Name: cmp.Or(a.Email, a.Name)}
	})
}

// unchanged reports whether a run went on from another one and left that work as it was.
func unchanged(k work.Run, all []work.Run) bool {
	return k.Commit != "" && slices.ContainsFunc(all, func(from work.Run) bool { return from.ID == k.From && from.Commit == k.Commit })
}

func toWebRun(k work.Run) web.Run {
	return web.Run{
		ID: k.ID, Decision: k.Decision, Task: toWebTask(k.Task), Engine: toWebEngineID(cmp.Or(k.Ordered.Engine, k.Engine)), Model: k.Model, State: toWebRunState[k.State], Why: k.Why,
		Button: toWebWorkButton(k.Button), Started: k.Started, Ended: k.Ended, Branch: k.Branch, Into: k.Into, Report: k.Report,
		Effort: k.Effort, TokensIn: int(k.TokensIn), TokensOut: int(k.TokensOut), Added: k.Added, Removed: k.Removed,
		Review: toWebReview(k.Review), ReviewWhy: k.ReviewWhy, Check: toWebCheck(k.Check), Files: k.Files, Mode: web.WorkMode(k.Mode),
		Empty: k.Empty, Next: k.Newer, Conflict: k.Conflict, Follow: k.Follow, Brought: k.Brought, Waits: k.Waits, Talk: k.Talk, Limit: toWebLimit(k.Limit), AccountGone: k.AccountGone, AtLimit: k.Wants == work.WantsLimit, CutOff: k.Wants == work.WantsCut,
		InTheWay: k.InTheWay, Paused: k.Paused, Reopens: k.Reopens, Reviewing: k.Reviewing, Still: k.Still,
		Dropped: convert(k.Dropped, func(d work.Dropped) web.WorkDropped { return web.WorkDropped(d) }),
	}
}

func toWebLimit(l *work.Limit) *web.WorkLimit {
	if l == nil {
		return nil
	}
	out := web.WorkLimit(*l)
	out.Engine = toWebEngineID(l.Engine)
	return &out
}

func toWebWorkButton(b *work.Button) web.WorkButton {
	if b == nil {
		return web.WorkButton{}
	}
	return web.WorkButton(*b)
}

// wouldNotBuild says that an Accept would leave the user's branch not building: with the
// connection, where there is one, and else with the work alone.
func wouldNotBuild(k work.Run) bool {
	if c := k.Connected; c != nil && c.Failed == "" {
		return c.Built == work.CheckFailed
	}
	return k.Builds != nil && k.Builds.State == work.CheckFailed
}

func toWebWorkEvent(e work.Event) web.WorkEvent {
	if e.Kind == work.Withdrawn {
		return web.WorkEvent{Kind: web.WorkAsked, Job: e.Job, Question: web.WorkQuestion{ID: e.Question.ID, Withdrawn: true}}
	}
	if e.Found != nil { // the page shows findings by themselves, and reads them out of the reviewer's own lines
		e.Text = ""
		for _, f := range e.Found {
			e.Text += "Finding: " + f.Serious + " | " + f.Place + " | " + f.Wrong + "\n"
		}
	}
	return web.WorkEvent{
		Kind: toWebWorkKind[e.Kind], Job: e.Job, Text: e.Text, On: e.On, Stopped: e.Stopped || placeEnded(e) && !isLeft(e), EndedByMarshal: e.Closed, Left: isLeft(e), Review: toWebReview(e.Review), Button: toWebWorkButton(e.Button),
		Activity: web.WorkActivity{ID: e.Activity.ID, Title: e.Activity.Title, State: string(e.Activity.State), Output: outputWith(e.Activity.Output, e.Activity.Why),
			Cut: e.Activity.Cut, Took: e.Activity.Took, Change: e.Activity.Change},
		Steps:    convert(e.Steps, func(s work.Step) web.WorkStep { return web.WorkStep{Title: s.Title, State: string(s.State)} }),
		Question: toWebWorkQuestion(e.Question), Mode: web.WorkMode(e.Mode), Design: e.Design,
	}
}

func toWebWorkQuestion(q work.Question) web.WorkQuestion {
	return web.WorkQuestion{ID: q.ID, Text: q.Text, Reason: q.Reason, Plan: q.Plan, At: q.At,
		Choices: convert(q.Choices, func(c work.Choice) web.WorkChoice { return web.WorkChoice(c) })}
}

var (
	toWebRunState = map[work.RunState]string{
		work.Running:     web.RunRunning,
		work.RunFinished: web.RunFinished,
		work.RunStopped:  web.RunStopped,
		work.RunFailed:   web.RunFailed,
		work.RunAccepted: web.RunAccepted,
		work.RunDeclined: web.RunDeclined,
	}
	toWebCheckState = map[work.CheckState]string{
		work.CheckPassed: web.CheckPassed,
		work.CheckFailed: web.CheckFailed,
		work.CheckNotRun: web.CheckNotRun,
	}
	toWebWorkKind = map[work.EventKind]string{
		work.TextPiece:    web.WorkTextPiece,
		work.Thinking:     web.WorkThinking,
		work.ActivityStep: web.WorkActivityStep,
		work.Asked:        web.WorkAsked,
		work.Progress:     web.WorkProgress,
		work.ToDo:         web.WorkToDo,
		work.Helpers:      web.WorkHelpers,
		work.ModeIs:       web.WorkModeIs,
		work.Finished:     web.WorkFinished,
		work.Failed:       web.WorkFailed,
	}
)

func toWebDelivery(d work.Delivery) web.Delivery {
	return web.Delivery{Branch: d.Branch, Into: d.Into}
}
