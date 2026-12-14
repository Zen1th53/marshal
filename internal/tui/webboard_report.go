package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/reportbuild"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webReportSource is the Web Board's Report a problem: the report /report
// and `marshal report` build, made in memory for the page. It does not save
// the report (the page's Download does) and sends nothing.
func (w *Workspace) webReportSource() webboard.ReportSource {
	return func(ctx context.Context) (webboard.ReportView, error) {
		built, err := reportbuild.Build(ctx, reportbuild.Options{Root: w.workDir, Dir: reportStateDir})
		if err != nil {
			return webboard.ReportView{}, err
		}
		view := webboard.ReportView{
			ID:       built.Report.ID,
			FileName: reportbuild.FileName(built.Report.ID),
			Summary:  []webboard.ReportField{},
			Text:     string(built.Data),
			Public:   bugreport.PublicSharing,
			Check:    bugreport.Leftovers(built.Data, built.Report),
		}
		if link, err := bugreport.IssueURL(built.Report); err == nil {
			view.Issue = link
		}
		for _, f := range reportbuild.Summary(built.Report) {
			view.Summary = append(view.Summary, webboard.ReportField{Name: f.Name, Value: f.Value})
		}
		return view, nil
	}
}
