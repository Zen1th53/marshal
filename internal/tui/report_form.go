package tui

import (
	"context"
	"net/url"
	"regexp"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// Report a problem lives on the Web Board: Settings → Report a problem is a
// form where the person writes what happened, pastes a log, previews exactly
// what would be sent and presses Submit. /report, the palette's "Report a
// problem" and r on a pause or error card open it; r opens it for that
// card's failure (#settings/report/<ref>). Without a Web Board, /report
// keeps the terminal-only report (commands_report.go) and `marshal report
// --send` sends from a terminal.

// reportThisHint is the key line pause and error cards add.
const reportThisHint = "r report this"

// reportFormOpening replaces the Web Board's opening line for the form.
const reportFormOpening = "Report a problem: opening the form in the Web Board. Nothing is sent until you press Submit there."

var (
	reportRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	reportFailureID  = regexp.MustCompile(`MR-[A-Z2-7]{8}`)
)

// homeReportRef is the failure a pause or error card on Home is about, and
// whether such a card is drawn: the crash card's MR- id, the paused run, or
// the task whose build failed. r opens the form for it.
func homeReportRef(b vm.Board, p homePrimary) (string, bool) {
	if d := b.Decision; d != nil {
		if d.Kind == decisionCrash && fromYouCard(d) {
			return reportFailureID.FindString(d.Summary), true
		}
		return "", false
	}
	if b.Paused != nil {
		return safeReportRef(b.Top.Run), true
	}
	if p.kind == "manual" && p.manual != nil && p.manual.failed {
		// Drawn as the failed-build card only while it is the From-you line.
		if from, _ := homeFromYou(b, p); from == b.NowLine.FromYou {
			return safeReportRef(p.manual.task), true
		}
	}
	return "", false
}

func safeReportRef(ref string) string {
	if reportRefPattern.MatchString(ref) {
		return ref
	}
	return ""
}

// reportFormFragment is the Web Board route of the form.
func reportFormFragment(ref string) string {
	if ref = safeReportRef(ref); ref == "" {
		return "#settings/report"
	}
	return "#settings/report/" + url.PathEscape(ref)
}

// openReportForm opens the form in the browser, or gives its link where no
// browser opens. ok is false when there is no Web Board to open.
func (w *Workspace) openReportForm(ctx context.Context, ref string) (answer string, err error, ok bool) {
	if w == nil {
		return "", errWorkspaceClosing, false
	}
	link, err := w.webBoardLink()
	if err != nil {
		return "", err, false
	}
	answer, err = w.presentWebBoardLink(ctx, link+reportFormFragment(ref))
	if answer == webOpeningText {
		answer = reportFormOpening
	}
	return answer, err, true
}

// homeReportKey is r on a pause or error card. The browser launch runs off
// the input loop.
func (w *Workspace) homeReportKey(ref string) {
	if !browserKeptClosed() && !headlessDisplay() {
		w.setOutput(reportFormOpening, false)
	}
	seq := w.outputSeq.Load()
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		resp, err, ok := w.openReportForm(ctx, ref)
		if !ok {
			resp, err = reportNoWebBoard(err), nil
		}
		w.postUI(ctx, func() {
			w.finishBrowserAnswer(seq, "/report", resp, err)
		})
	})
}

// reportNoWebBoard says where to report when the Web Board cannot open.
func reportNoWebBoard(err error) string {
	why := "it is not running"
	if err != nil {
		why = err.Error()
	}
	return "The Web Board is not available here (" + why + "). Type /report --terminal for the report in this terminal, or run marshal report --send in a shell."
}

// homeReportTarget is homeReportRef for the card Home draws now.
func (w *Workspace) homeReportTarget() (string, bool) {
	if w.launchBlocked() {
		// r retries the blocked launch there.
		return "", false
	}
	b := w.boardV2()
	ref, ok := homeReportRef(b, homePrimaryOf(b, w.homeIn()))
	if !ok {
		return "", false
	}
	if b.Decision != nil && w.boardUI.decisionRev == "" {
		// The crash card is not drawn (cut off a short screen).
		return "", false
	}
	return ref, true
}
