package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// workOfWeb is what Functions, Tasks and Reviews need in the Web window, answered
// by the work branch.
func (r *root) workOfWeb() web.WorkNeeds {
	return web.WorkNeeds{
		Functions: func(ctx context.Context) []web.Function {
			return convert(r.work.Functions(ctx), func(f work.Function) web.Function {
				return web.Function{ID: f.ID, Name: f.Name, Does: f.Does, Ready: f.Ready, Why: f.Why, Prepare: (*web.Preparable)(f.Prepare)}
			})
		},
		Prepare: r.work.Prepare,
		Plan: func(ctx context.Context, text string, files []web.WorkFile, with web.WorkWith) <-chan web.WorkEvent {
			return relay(r.plan(ctx, work.PlanOrder{Text: text, Engine: fromWebWith(with),
				Files: convert(files, func(f web.WorkFile) work.File { return work.File{Path: f.Path, Name: f.Name} })}), toWebWorkEvent)
		},
		Tasks: func() ([]web.Task, error) {
			all, err := r.work.TaskList()
			return convert(all, toWebPlanned), err
		},
		TasksText: r.work.TasksText,
		SaveTasks: func(text string) ([]web.Task, error) {
			all, err := r.work.SaveTasksText(text)
			return convert(all, toWebTask), err
		},
		Build: func(ctx context.Context, t web.Task, with web.WorkWith) <-chan web.WorkEvent {
			return relay(r.build(ctx, work.BuildOrder{Task: fromWebTask(t), Engine: fromWebWith(with)}), toWebWorkEvent)
		},
		Review: func(ctx context.Context, run string, with web.WorkWith) <-chan web.WorkEvent {
			return relay(r.review(ctx, work.ReviewOrder{Run: run, Engine: fromWebWith(with)}), toWebWorkEvent)
		},
		Runs: func() ([]web.Run, error) {
			all, err := r.work.Runs()
			return convert(all, toWebRun), err
		},
		Watch: func(ctx context.Context, run string) (<-chan web.WorkEvent, bool) {
			events, runs := r.work.Watch(ctx, run)
			if !runs {
				return nil, false
			}
			return relayUntil(ctx, events, toWebWorkEvent), true
		},
		Diff: func(ctx context.Context, run string) (web.Diff, error) {
			d, err := r.work.Diff(ctx, run)
			return web.Diff{Added: d.Added, Removed: d.Removed, Files: convert(d.Files, func(c work.Changed) web.Changed {
				return web.Changed{Path: c.Path, Was: c.Was, Change: c.Change, Added: c.Added, Removed: c.Removed, Binary: c.Binary,
					Lines: convert(c.Lines, func(l work.Line) web.WorkLine { return web.WorkLine(l) })}
			})}, err
		},
		Accept: func(ctx context.Context, run string) (web.Delivery, error) {
			d, err := r.accept(ctx, run)
			return web.Delivery(d), err
		},
		Decline: func(ctx context.Context, run string) (web.Delivery, error) {
			d, err := r.decline(ctx, run)
			return web.Delivery(d), err
		},
		StopJob:   r.work.Stop,
		AnswerJob: r.work.Answer,
	}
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
	out.After, out.Files, out.Shares = p.After, p.Files, p.Shares
	return out
}

func toWebRun(k work.Run) web.Run {
	out := web.Run{
		ID: k.ID, Task: toWebTask(k.Task), Engine: toWebEngineID(k.Engine), Model: k.Model, State: toWebRunState[k.State], Why: k.Why,
		Button: toWebWorkButton(k.Button), Started: k.Started, Ended: k.Ended, Branch: k.Branch, Into: k.Into, Report: k.Report,
	}
	if k.Review != nil {
		out.Review = &web.Review{Engine: k.Review.Engine, Model: k.Review.Model, At: k.Review.At,
			Findings: convert(k.Review.Findings, func(f work.Finding) web.WorkFinding { return web.WorkFinding(f) })}
	}
	return out
}

func toWebWorkButton(b *work.Button) web.WorkButton {
	if b == nil {
		return web.WorkButton{}
	}
	return web.WorkButton(*b)
}

func toWebWorkEvent(e work.Event) web.WorkEvent {
	return web.WorkEvent{
		Kind: toWebWorkKind[e.Kind], Job: e.Job, Text: e.Text, On: e.On, Stopped: e.Stopped, Button: toWebWorkButton(e.Button),
		Activity: web.WorkActivity{ID: e.Activity.ID, Title: e.Activity.Title, State: string(e.Activity.State)},
		Question: web.WorkQuestion{ID: e.Question.ID, Text: e.Question.Text,
			Choices: convert(e.Question.Choices, func(c work.Choice) web.WorkChoice { return web.WorkChoice{ID: c.ID, Label: c.Label} })},
	}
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
	toWebWorkKind = map[work.EventKind]string{
		work.TextPiece:    web.WorkTextPiece,
		work.Thinking:     web.WorkThinking,
		work.ActivityStep: web.WorkActivityStep,
		work.Asked:        web.WorkAsked,
		work.Progress:     web.WorkProgress,
		work.Finished:     web.WorkFinished,
		work.Failed:       web.WorkFailed,
	}
)
