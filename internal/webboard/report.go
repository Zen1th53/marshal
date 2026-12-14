package webboard

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// The Settings view's "Report a problem" is a form (problem.go) that
// sends a report only on Submit. Its second option, "share it yourself",
// reads GET /api/report: a fresh scrubbed problem report, the one
// `marshal report` builds, made in memory. The page shows its summary, keeps
// the full text folded until the owner opens it, saves it with a Download
// button and links the prefilled GitHub issue. GET /api/report saves and
// sends nothing. (Building it records a crash the runtime left since the
// last start, as every report build does.)

// ReportField is one line of the report's summary.
type ReportField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ReportView is one built report as the page receives it.
type ReportView struct {
	ID       string        `json:"id"`
	FileName string        `json:"fileName"`
	Summary  []ReportField `json:"summary"`
	// Text is the full Markdown report, the exact bytes Download saves.
	Text string `json:"text"`
	// Check lists what the owner should still look at by eye before
	// sharing (bugreport.Leftovers).
	Check []string `json:"check"`
	// Public is false in a build that shares reports only through an
	// administrator; the page then says so instead of naming GitHub.
	Public bool `json:"public"`
	// Issue is the prefilled GitHub issue, the second way to share the
	// report ("" in a build without public sharing).
	Issue string `json:"issue"`
}

// ReportSource builds a report; it must not save or send it.
type ReportSource func(ctx context.Context) (ReportView, error)

type reportPointer = atomic.Pointer[ReportSource]

// reportMaxText bounds what the page is given; a rendered report is at
// most 48 KiB.
const reportMaxText = 64 << 10

var (
	reportIDPattern       = regexp.MustCompile(`^MR-[A-Z2-7]{8}$`)
	reportFileNamePattern = regexp.MustCompile(`^marshal-report-MR-[A-Z2-7]{8}\.md$`)
)

// ConfigureReport enables GET /api/report.
func (s *Server) ConfigureReport(src ReportSource) {
	if src == nil {
		s.report.Store(nil)
		return
	}
	s.report.Store(&src)
}

// serveReport is GET /api/report, after the Host and bearer checks. One
// build runs at a time.
func (s *Server) serveReport(w http.ResponseWriter, q *http.Request) {
	if !s.memoryOriginOK(w, q) {
		return
	}
	src := s.report.Load()
	if src == nil {
		refuse(w, http.StatusServiceUnavailable, "Problem reports are not available in this session; run marshal report in a terminal.")
		return
	}
	if !s.reportBusy.TryLock() {
		refuse(w, http.StatusTooManyRequests, "A report is being built; try again in a moment.")
		return
	}
	defer s.reportBusy.Unlock()
	view, err := (*src)(q.Context())
	if err != nil || !validReportView(view) {
		refuse(w, http.StatusServiceUnavailable, "The report could not be built; run marshal report in a terminal.")
		return
	}
	if view.Summary == nil {
		view.Summary = []ReportField{}
	}
	if view.Check == nil {
		view.Check = []string{}
	}
	if !s.allowRead(w, q) {
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// validReportView keeps a malformed view off the page: the download name
// is fixed by the id, and the text is bounded UTF-8.
func validReportView(v ReportView) bool {
	return reportIDPattern.MatchString(v.ID) &&
		reportFileNamePattern.MatchString(v.FileName) &&
		v.FileName == "marshal-report-"+v.ID+".md" &&
		len(v.Text) > 0 && len(v.Text) <= reportMaxText && utf8.ValidString(v.Text) &&
		len(v.Summary) <= 32 && len(v.Check) <= 32 &&
		(v.Issue == "" || strings.HasPrefix(v.Issue, "https://github.com/Zen1th53/marshal/issues/new?") && len(v.Issue) <= 4096)
}
