package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// installOfTerminal is what first use, updates and reports need in the terminal
// window, answered by the install branch.
func (r *root) installOfTerminal() terminal.Install {
	return terminal.Install{
		Version:   version,
		Uninstall: r.uninstall,
		FirstUse: func(ctx context.Context) []terminal.Check {
			return convert(r.firstUse(ctx), toTerminalCheck)
		},
		SaveGitName:   r.work.SaveIdentity,
		OpenFolder:    func(_ context.Context, folder string) error { return r.openFolder(folder) },
		LookForUpdate: func(ctx context.Context) terminal.Update { return terminal.Update(r.install.LookForUpdate(ctx)) },
		NewVersion:    func(ctx context.Context) terminal.Update { return terminal.Update(r.install.NewVersion(ctx)) },
		InstallUpdate: func(ctx context.Context, version string) <-chan terminal.UpdateLine {
			return relay(r.install.InstallUpdate(ctx, version), func(p install.Progress) terminal.UpdateLine { return terminal.UpdateLine(p) })
		},
		PrepareReport: func(words, contact string) (terminal.Report, error) {
			b, err := r.install.PrepareReportWithContact(words, contact)
			return terminal.Report{ID: b.ID, Fields: convert(b.Fields, toTerminalField), Button: b.Button}, err
		},
		SendReport: func(ctx context.Context, id string) terminal.Outcome {
			return terminal.Outcome(r.install.SendBugReport(ctx, id))
		},
		KeepReport: func(id string) terminal.Outcome { return terminal.Outcome(r.install.KeepBugReport(id)) },
		EarlierReports: func() []terminal.EarlierReport {
			return convert(r.install.EarlierReports(), func(e install.EarlierReport) terminal.EarlierReport {
				return terminal.EarlierReport{At: e.Time, About: e.About, Sentence: e.Sentence, Sent: e.Sent, File: e.File}
			})
		},
		Inventory: func(ctx context.Context) []terminal.InventoryLine {
			return convert(r.install.Inventory(ctx), func(i install.InventoryLine) terminal.InventoryLine {
				out := terminal.InventoryLine{Name: i.Name, Value: i.Value, From: i.From, Problem: i.Problem}
				if i.Button != nil {
					out.Button = &terminal.CheckButton{Label: i.Button.Label, Web: i.Button.Web, Step: string(i.Button.Step)}
				}
				return out
			})
		},
		Crashed: func(ctx context.Context) (*terminal.CrashQuestion, *terminal.Outcome) {
			q, o := r.install.Crashed(ctx)
			if q == nil {
				return nil, (*terminal.Outcome)(o)
			}
			return &terminal.CrashQuestion{ID: q.ID, Sentence: q.Sentence, Fields: convert(q.Fields, toTerminalField),
				Choices: convert(q.Choices, func(c install.Choice) terminal.QuestionChoice {
					return terminal.QuestionChoice{ID: c.ID, Label: c.Label}
				})}, (*terminal.Outcome)(o)
		},
		AnswerCrash: func(ctx context.Context, question, choice string) terminal.Outcome {
			return terminal.Outcome(r.install.AnswerCrash(ctx, question, choice))
		},
	}
}

func toTerminalCheck(c install.Check) terminal.Check {
	out := terminal.Check{Name: c.Name, Ready: c.Ready, Sentence: c.Sentence, CanWait: c.CanWait, Ways: convert(c.Ways, toTerminalCheck)}
	if c.Button != nil {
		out.Button = &terminal.CheckButton{Label: c.Button.Label, Web: c.Button.Web, Step: string(c.Button.Step)}
	}
	return out
}

func toTerminalField(f install.Field) terminal.ReportField { return terminal.ReportField(f) }
