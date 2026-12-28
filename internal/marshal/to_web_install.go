package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/web"
)

// installOfWeb is what first use, updates and reports need in the Web window,
// answered by the install and the project branch.
func (r *root) installOfWeb() web.InstallNeeds {
	return web.InstallNeeds{
		Version:   version,
		Uninstall: r.uninstall,
		FirstUse: func(ctx context.Context) []web.Check {
			return convert(r.checks(ctx), func(c install.Check) web.Check {
				out := web.Check{Name: c.Name, Ready: c.Ready, Sentence: c.Sentence, CanWait: c.CanWait}
				out.Button = toWebInstallButton(c.Button)
				return out
			})
		},
		SaveIdentity: r.work.SaveIdentity,
		Folders: func() ([]web.Folder, error) {
			all, err := r.folders()
			return convert(all, func(p project.Recent) web.Folder { return web.Folder{Path: p.Folder, Name: p.Name, Opened: p.Opened} }), err
		},
		FoldersIn: func(folder string) (web.FoldersInside, error) {
			in, err := r.project.FoldersIn(folder)
			one := func(f project.Folder) web.Folder { return web.Folder{Path: f.Path, Name: f.Name} }
			return web.FoldersInside{Folder: one(in.Folder), Up: in.Up, Folders: convert(in.Folders, one)}, err
		},
		OpenFolder: func(_ context.Context, folder string) (string, error) { return startsAnew, r.openFolder(folder) },
		Inventory: func(ctx context.Context) []web.InventoryLine {
			return convert(r.install.Inventory(ctx), func(i install.InventoryLine) web.InventoryLine {
				return web.InventoryLine{Name: i.Name, Value: i.Value, From: i.From, Problem: i.Problem, Button: toWebInstallButton(i.Button)}
			})
		},
		LookForUpdate: func(ctx context.Context) web.Update { return web.Update(r.install.LookForUpdate(ctx)) },
		NewVersion:    func(ctx context.Context) web.Update { return web.Update(r.install.NewVersion(ctx)) },
		Sent: func(context.Context) ([]web.SentReport, error) {
			return convert(r.install.EarlierReports(), func(e install.EarlierReport) web.SentReport {
				return web.SentReport{At: e.Time, About: e.About, State: e.Sentence, File: e.File, Sent: e.Sent}
			}), nil
		},
		InstallUpdate: func(ctx context.Context, version string) <-chan web.UpdateLine {
			return relay(r.update(ctx, version), func(p install.Progress) web.UpdateLine { return web.UpdateLine(p) })
		},
		PrepareReportWith: func(words, contact string) (web.Report, error) {
			b, err := r.install.PrepareReportWithContact(words, contact)
			return web.Report{ID: b.ID, Fields: convert(b.Fields, toWebField), Button: b.Button, Issue: b.Issue}, err
		},
		KeepReport: func(id string) web.Outcome { return web.Outcome(r.install.KeepBugReport(id)) },
		ReportFile: r.install.BugReportFile,
		SendReport: func(ctx context.Context, id string) web.Outcome { return web.Outcome(r.install.SendBugReport(ctx, id)) },
		Changed:    r.install.Changed,
		Moved: func() (string, bool) {
			was, ask := r.movedFrom()
			return was.Folder, ask
		},
		AnswerMoved: r.answerMoved,
		Crashed: func(ctx context.Context) (*web.CrashQuestion, *web.Outcome) {
			q, o := r.install.Crashed(ctx)
			if q == nil {
				return nil, (*web.Outcome)(o)
			}
			return &web.CrashQuestion{ID: q.ID, Sentence: q.Sentence, Fields: convert(q.Fields, toWebField),
				Choices: convert(q.Choices, func(c install.Choice) web.InstallChoice { return web.InstallChoice(c) })}, (*web.Outcome)(o)
		},
		AnswerCrash: func(ctx context.Context, question, choice string) web.Outcome {
			return web.Outcome(r.install.AnswerCrash(ctx, question, choice))
		},
	}
}

func toWebInstallButton(b *install.Button) web.InstallButton {
	if b == nil {
		return web.InstallButton{}
	}
	out := web.InstallButton{Label: b.Label, Web: b.Web, Step: string(b.Step)}
	if b.Step == install.StepGitName {
		out.Step = web.StepIdentity
	}
	return out
}

func toWebField(f install.Field) web.Field { return web.Field(f) }
