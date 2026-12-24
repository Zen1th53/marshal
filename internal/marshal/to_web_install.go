package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/web"
)

// installOfWeb is what first use, updates and reports need in the Web window,
// answered by the install branch. ChooseFolder stays empty: no branch offers the
// change to another project while Marshal runs.
func (r *root) installOfWeb() web.InstallNeeds {
	return web.InstallNeeds{
		Version: version,
		FirstUse: func(ctx context.Context) []web.Check {
			return convert(r.checks(ctx), func(c install.Check) web.Check {
				out := web.Check{Name: c.Name, Ready: c.Ready, Sentence: c.Sentence}
				if c.Button != nil {
					out.Button = web.InstallButton{Label: c.Button.Label, Web: c.Button.Web, Step: string(c.Button.Step)}
				}
				return out
			})
		},
		LookForUpdate: func(ctx context.Context) web.Update { return web.Update(r.install.LookForUpdate(ctx)) },
		NewVersion:    func(ctx context.Context) web.Update { return web.Update(r.install.NewVersion(ctx)) },
		Sent: func(context.Context) ([]web.SentReport, error) {
			return convert(r.install.EarlierReports(), func(e install.EarlierReport) web.SentReport {
				return web.SentReport{At: e.Time, About: e.About, State: e.Sentence}
			}), nil
		},
		InstallUpdate: func(ctx context.Context, version string) <-chan web.UpdateLine {
			return relay(r.install.InstallUpdate(ctx, version), func(p install.Progress) web.UpdateLine { return web.UpdateLine(p) })
		},
		PrepareReport: func(words string) (web.Report, error) {
			b, err := r.install.PrepareBugReport(words)
			return web.Report{ID: b.ID, Fields: convert(b.Fields, toWebField), Button: b.Button}, err
		},
		SendReport: func(ctx context.Context, id string) web.Outcome { return web.Outcome(r.install.SendBugReport(ctx, id)) },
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

func toWebField(f install.Field) web.Field { return web.Field(f) }
