package marshal

import (
	"context"
	"slices"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// workOfTerminal is what the functions need in the terminal window, answered
// by the work branch.
func (r *root) workOfTerminal() terminal.Work {
	return terminal.Work{
		Functions: func(ctx context.Context) []terminal.Function {
			return convert(r.work.Functions(ctx), func(f work.Function) terminal.Function {
				return terminal.Function{ID: f.ID, Name: f.Name, Does: f.Does, Ready: f.Ready, Why: f.Why, Prepare: (*terminal.Preparation)(f.Prepare)}
			})
		},
		Prepare: r.work.Prepare,
		Plan: func(ctx context.Context, text string, files []terminal.File, c terminal.Choice) <-chan terminal.Event {
			return relay(r.plan(ctx, work.PlanOrder{Text: text, Engine: fromTerminalChoice(c),
				Files: convert(files, func(f terminal.File) work.File { return work.File{Path: f.Path, Name: f.Name} })}), toTerminalWorkEvent)
		},
		Tasks: func() ([]terminal.Task, error) {
			all, err := r.work.TaskList()
			// This window offers Build at everything it lists, so what is merged stays out.
			all = slices.DeleteFunc(all, func(p work.Planned) bool { return p.State == work.TaskDone })
			return convert(all, func(p work.Planned) terminal.Task { return toTerminalTask(p.Task) }), err
		},
		TasksText: r.work.TasksText,
		SaveTasks: func(text string) ([]terminal.Task, error) {
			all, err := r.work.SaveTasksText(text)
			return convert(all, toTerminalTask), err
		},
		Build: func(ctx context.Context, t terminal.Task, c terminal.Choice) <-chan terminal.Event {
			return relay(r.build(ctx, work.BuildOrder{Task: work.Task(t), Engine: fromTerminalChoice(c)}), toTerminalWorkEvent)
		},
		Review: func(ctx context.Context, run string, c terminal.Choice) <-chan terminal.Event {
			return relay(r.review(ctx, work.ReviewOrder{Run: run, Engine: fromTerminalChoice(c)}), toTerminalWorkEvent)
		},
		Runs: func() ([]terminal.Run, error) {
			all, err := r.work.Runs()
			return convert(all, toTerminalRun), err
		},
		Watch: func(ctx context.Context, run string) (<-chan terminal.Event, bool) {
			events, runs := r.work.Watch(ctx, run)
			if !runs {
				return nil, false
			}
			return relayUntil(ctx, events, toTerminalWorkEvent), true
		},
		Diff: func(ctx context.Context, run string) (terminal.Diff, error) {
			d, err := r.work.Diff(ctx, run)
			return terminal.Diff{Added: d.Added, Removed: d.Removed, Files: convert(d.Files, func(c work.Changed) terminal.Changed {
				return terminal.Changed{Path: c.Path, Was: c.Was, Change: c.Change, Added: c.Added, Removed: c.Removed, Binary: c.Binary,
					Lines: convert(c.Lines, func(l work.Line) terminal.DiffLine { return terminal.DiffLine(l) })}
			})}, err
		},
		Accept: func(ctx context.Context, run string) (terminal.Delivery, error) {
			d, err := r.accept(ctx, run)
			return terminal.Delivery(d), err
		},
		Decline: func(ctx context.Context, run string) (terminal.Delivery, error) {
			d, err := r.decline(ctx, run)
			return terminal.Delivery(d), err
		},
		StopJob:   r.work.Stop,
		AnswerJob: r.work.Answer,
	}
}

func toTerminalTask(t work.Task) terminal.Task { return terminal.Task(t) }

func toTerminalRun(k work.Run) terminal.Run {
	out := terminal.Run{
		ID: k.ID, Task: terminal.Task(k.Task), Engine: k.Engine, Model: k.Model, State: toTerminalRunState[k.State], Why: k.Why,
		Button: toTerminalWorkButton(k.Button), Started: k.Started, Ended: k.Ended, Branch: k.Branch, Into: k.Into, Report: k.Report,
	}
	if k.Review != nil {
		out.Review = &terminal.Review{Engine: k.Review.Engine, Model: k.Review.Model, At: k.Review.At,
			Findings: convert(k.Review.Findings, func(f work.Finding) terminal.Finding { return terminal.Finding(f) })}
	}
	return out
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

func toTerminalWorkEvent(e work.Event) terminal.Event {
	out := terminal.Event{Kind: toTerminalWorkKind[e.Kind], Job: e.Job, Text: e.Text, On: e.On, Stopped: e.Stopped, Button: toTerminalWorkButton(e.Button),
		Facts: terminal.Facts{Engine: e.Facts.Engine, Model: e.Facts.Model, TokensIn: int(e.Facts.TokensIn), TokensOut: int(e.Facts.TokensOut), Took: e.Facts.Duration}}
	switch e.Kind {
	case work.ActivityStep:
		out.Title, out.State = e.Activity.Title, toTerminalWorkState[e.Activity.State]
	case work.Asked:
		out.QuestionID, out.Text = e.Question.ID, e.Question.Text
		out.Choices = convert(e.Question.Choices, func(c work.Choice) terminal.QuestionChoice {
			return terminal.QuestionChoice{ID: c.ID, Label: c.Label}
		})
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
		work.Progress:     terminal.Progress,
		work.Finished:     terminal.Finished,
		work.Failed:       terminal.Failed,
	}
	toTerminalWorkState = map[work.ActivityState]terminal.ActivityState{
		work.ActivityStarted: terminal.ActivityStarted,
		work.ActivityDone:    terminal.ActivityDone,
		work.ActivityFailed:  terminal.ActivityFailed,
	}
)
