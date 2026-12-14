package webboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/reportbuild"
)

// The Settings view's "Report a problem" form: the person writes a summary,
// pastes a log into Details, may leave a contact, chooses whether to attach
// the generated report and whether it is a security problem, and presses
// Preview. POST /api/report/preview scrubs everything (reportbuild) and
// answers with the exact text that would leave the computer and a
// single-use token for exactly those bytes. Submit posts the token to
// POST /api/report/send, which scrubs again and sends that body once; a
// second send needs a new Preview and a new click. GET /api/report/results
// lists the last results for Settings.

const (
	problemPreviewPath = "/api/report/preview"
	problemSendPath    = "/api/report/send"
	problemResultsPath = "/api/report/results"
	// problemMaxRequest bounds a preview request: well over the 32 KiB
	// details limit, so a longer paste is cut with a note, not refused.
	problemMaxRequest = 512 << 10
	// problemDraftLife is how long a preview may be submitted.
	problemDraftLife = 30 * time.Minute
	problemMaxDrafts = 8
)

// ProblemConfig enables the Report a problem form.
type ProblemConfig struct {
	// Root is the folder the reports describe.
	Root string
	// Dir is the problem-report folder; nil means bugreport.Dir.
	Dir func() (string, error)
}

type problemPointer = atomic.Pointer[ProblemConfig]

type problemDraft struct {
	draft   reportbuild.ProblemDraft
	bearer  string
	expires time.Time
}

// ProblemRequest is what the form posts to Preview.
type ProblemRequest struct {
	Summary   string `json:"summary"`
	Details   string `json:"details"`
	Contact   string `json:"contact"`
	Attach    bool   `json:"attach"`
	Security  bool   `json:"security"`
	FailureID string `json:"failureId"`
}

// ProblemPreview is the exact text Submit would send.
type ProblemPreview struct {
	Token   string                     `json:"token"`
	ID      string                     `json:"id"`
	Text    string                     `json:"text"`
	Body    string                     `json:"body"`
	Removed reportbuild.ProblemRemoved `json:"removed"`
	Notes   []string                   `json:"notes"`
	Line    string                     `json:"line"`
	Public  bool                       `json:"public"`
	// Issue is the prefilled GitHub issue, the second option ("" when the
	// build has none or the report is a security problem).
	Issue string `json:"issue"`
}

// ConfigureProblemReports enables the form's preview, send and results.
func (s *Server) ConfigureProblemReports(cfg *ProblemConfig) {
	s.problem.Store(cfg)
}

// problemOriginOK holds a POST to the Board's own page: an Origin is
// required and must be the Board's, as for actions.
func (s *Server) problemOriginOK(w http.ResponseWriter, q *http.Request) bool {
	if !s.originAllowed(q.Header.Get("Origin")) {
		refuse(w, http.StatusForbidden, "A problem report is sent only from the Board's own page.")
		return false
	}
	if site := q.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		refuse(w, http.StatusForbidden, "A problem report is sent only from the Board's own page.")
		return false
	}
	if mt, _, err := mime.ParseMediaType(q.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		refuse(w, http.StatusUnsupportedMediaType, "Send the form as application/json.")
		return false
	}
	return true
}

// serveProblem is POST /api/report/preview and /api/report/send, after the
// Host and bearer checks.
func (s *Server) serveProblem(w http.ResponseWriter, q *http.Request) {
	if !s.problemOriginOK(w, q) {
		return
	}
	cfg := s.problem.Load()
	if cfg == nil {
		refuse(w, http.StatusServiceUnavailable, "Problem reports are not available in this session; run marshal report --send in a terminal.")
		return
	}
	if q.URL.Path == problemPreviewPath {
		s.serveProblemPreview(w, q, cfg)
		return
	}
	s.serveProblemSend(w, q, cfg)
}

func decodeStrict(w http.ResponseWriter, q *http.Request, limit int64, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, q.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			refuse(w, http.StatusRequestEntityTooLarge, "The form is too large; paste less than 512 KiB.")
			return false
		}
		refuse(w, http.StatusBadRequest, "The form could not be read.")
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		refuse(w, http.StatusBadRequest, "The form could not be read.")
		return false
	}
	return true
}

func (s *Server) serveProblemPreview(w http.ResponseWriter, q *http.Request, cfg *ProblemConfig) {
	var req ProblemRequest
	if !decodeStrict(w, q, problemMaxRequest, &req) {
		return
	}
	if req.FailureID != "" && !bugreport.ValidReportID(req.FailureID) {
		refuse(w, http.StatusBadRequest, "The failure id is not a report id (MR- and 8 letters or digits).")
		return
	}
	if !s.reportBusy.TryLock() {
		refuse(w, http.StatusTooManyRequests, "A report is being built; try again in a moment.")
		return
	}
	draft, err := reportbuild.PrepareProblem(q.Context(), reportbuild.ProblemInput{
		Root: cfg.Root, Dir: cfg.Dir, FailureID: req.FailureID,
		Summary: req.Summary, Details: req.Details, Contact: req.Contact,
		Attach: req.Attach, Security: req.Security,
	})
	s.reportBusy.Unlock()
	if errors.Is(err, reportbuild.ErrProblemSummary) {
		refuse(w, http.StatusBadRequest, "Write a summary of the problem first.")
		return
	}
	if err != nil {
		refuse(w, http.StatusServiceUnavailable, "The report could not be prepared; run marshal report --send in a terminal.")
		return
	}
	token, err := randomToken(32)
	if err != nil {
		refuse(w, http.StatusServiceUnavailable, "The report could not be prepared; try again.")
		return
	}
	if !s.allowRead(w, q) {
		return
	}
	now := time.Now()
	s.problemMu.Lock()
	if s.problemDrafts == nil {
		s.problemDrafts = map[string]problemDraft{}
	}
	for k, d := range s.problemDrafts {
		if now.After(d.expires) {
			delete(s.problemDrafts, k)
		}
	}
	for len(s.problemDrafts) >= problemMaxDrafts {
		oldest := ""
		for k, d := range s.problemDrafts {
			if oldest == "" || d.expires.Before(s.problemDrafts[oldest].expires) {
				oldest = k
			}
		}
		delete(s.problemDrafts, oldest)
	}
	s.problemDrafts[token] = problemDraft{draft: draft, bearer: bearer(q), expires: now.Add(problemDraftLife)}
	s.problemMu.Unlock()

	view := ProblemPreview{
		Token: token, ID: draft.Payload.ID, Text: draft.PreviewText(), Body: string(draft.Body),
		Removed: draft.Removed, Notes: draft.Notes, Line: draft.Summary(), Public: bugreport.PublicSharing,
	}
	if view.Notes == nil {
		view.Notes = []string{}
	}
	if !req.Security {
		view.Issue = draft.Issue
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) serveProblemSend(w http.ResponseWriter, q *http.Request, cfg *ProblemConfig) {
	var req struct {
		Token string `json:"token"`
	}
	if !decodeStrict(w, q, 1024, &req) {
		return
	}
	s.problemMu.Lock()
	d, ok := s.problemDrafts[req.Token]
	if ok {
		// One Submit sends one preview, once.
		delete(s.problemDrafts, req.Token)
	}
	s.problemMu.Unlock()
	if !ok || req.Token == "" || time.Now().After(d.expires) || !equalSecret(d.bearer, bearer(q)) {
		refuse(w, http.StatusConflict, "Preview the report again, then press Submit.")
		return
	}
	if !s.problemSendBusy.TryLock() {
		refuse(w, http.StatusTooManyRequests, "A report is being sent; wait for its result.")
		return
	}
	defer s.problemSendBusy.Unlock()
	ctx, cancel := context.WithTimeout(q.Context(), 30*time.Second)
	defer cancel()
	out, err := reportbuild.SendProblem(ctx, d.draft, reportbuild.SendOptions{Root: cfg.Root, Dir: cfg.Dir})
	if err != nil {
		refuse(w, http.StatusConflict, err.Error())
		return
	}
	if !s.allowRead(w, q) {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// serveProblemResults is GET /api/report/results: the last results, newest
// first, for Settings.
func (s *Server) serveProblemResults(w http.ResponseWriter, q *http.Request) {
	if !s.memoryOriginOK(w, q) {
		return
	}
	cfg := s.problem.Load()
	if cfg == nil {
		writeJSON(w, http.StatusOK, map[string]any{"results": []reportbuild.ProblemOutcome{}})
		return
	}
	results := reportbuild.ProblemResults(cfg.Dir)
	out := make([]reportbuild.ProblemOutcome, 0, len(results))
	for i := len(results) - 1; i >= 0; i-- {
		out = append(out, results[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}
