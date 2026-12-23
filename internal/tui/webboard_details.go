package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The Web Board's run details are read from what the run retained: the
// pause, the MCP failure, each task's latest hand-in and review, and the
// project's recent conversation. The one thing asked of Git is how many lines a
// result changed, once per result; a diff is the one the hand-in kept, paged by pageTaskDiff. The page's run
// scope is the run id; a diff is bound to its task and result commit.

// maxDetailAttempts bounds the hand-in attempts read per task.
const maxDetailAttempts = 32

// webSecret redacts what the terminal Board redacts: the detectors and the
// secrets this workspace knows.
func (w *Workspace) webSecret(text string) string {
	return RedactContent(text, w.GetUIState().KnownSecrets)
}

func (w *Workspace) webSecrets(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		out = append(out, w.webSecret(s))
	}
	return out
}

// opaque conceals an internal identity while keeping it comparable.
func opaque(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:8])
}

func (w *Workspace) webDetailsSource() webboard.DetailsSource {
	return webboard.DetailsSource{
		Scope:    func(ctx context.Context) string { _, id, _ := w.webDetailRun(ctx); return id },
		Details:  w.webRunDetails,
		Diff:     w.webTaskDiff,
		Messages: w.webRetainedMessages,
	}
}

// webDetailRun is the Board's run now, with the service that holds it.
func (w *Workspace) webDetailRun(ctx context.Context) (*app.MarshalService, string, marshal.Run) {
	if w.runtime == nil {
		return nil, "", marshal.Run{}
	}
	m := w.marshalSession()
	m.mu.Lock()
	runID, service := m.runID, m.service
	m.mu.Unlock()
	if service == nil {
		service = w.runtime.Marshal()
	}
	if runID == "" {
		runID = w.finishedRunID()
	}
	if service == nil || runID == "" {
		return nil, "", marshal.Run{}
	}
	record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, runID)
	if errors.Is(err, model.ErrNotFound) && w.currentRunID() != runID {
		// A chat opened after a run closed works under a new ID that has no
		// record yet. Until that run is on screen the Board shows the
		// finished one, so its evidence is still the one asked for.
		if runID = firstNonEmpty(w.currentRunID(), w.finishedRunID()); runID == "" {
			return nil, "", marshal.Run{}
		}
		record, err = service.Store.GetMarshalRun(ctx, service.ProjectID, runID)
	}
	if err != nil {
		return nil, "", marshal.Run{}
	}
	return service, runID, record.Value
}

// finishedRunID is the last finished run, or the newest one retained.
func (w *Workspace) finishedRunID() string {
	if last := w.lastRun.Load(); last != nil {
		return last.panel.RunID
	}
	if history := w.manualRunHistory.Load(); history != nil && len(*history) != 0 {
		return (*history)[0].panel.RunID
	}
	return ""
}

// latestAttempt is the newest stored hand-in of a task and its attempt.
func latestAttempt(ctx context.Context, service *app.MarshalService, runID string, t marshal.Task) (marshal.HandIn, int, bool) {
	var found marshal.HandIn
	n := 0
	for attempt := t.EvidenceAttemptBase + 1; attempt <= t.EvidenceAttemptBase+maxDetailAttempts; attempt++ {
		stored, err := service.Store.GetMarshalHandIn(ctx, runID, t.PlanTaskID, attempt)
		if errors.Is(err, model.ErrNotFound) {
			continue
		}
		if err != nil {
			break
		}
		found, n = stored.Value, attempt
	}
	return found, n, n > 0
}

func limitLines(limits []model.Limit) []string {
	var out []string
	for _, l := range limits {
		out = append(out, strings.TrimSpace(l.Subject+": kept "+fmt.Sprint(l.KeptBytes)+" of "+fmt.Sprint(l.ActualBytes)+" bytes. "+l.Action))
	}
	return out
}

// webRunDetails is the run's details; with no run it still carries the MCP
// failure.
func (w *Workspace) webRunDetails(ctx context.Context) webboard.RunDetails {
	d := webboard.RunDetails{MCP: webToolsWords(w.webSecret(w.mcpFailure()))}
	service, runID, run := w.webDetailRun(ctx)
	if service == nil {
		return d
	}
	d.Run, d.Scope = runID, runID
	if p := run.Pause; p != nil && run.State == marshal.AwaitingUser {
		d.Paused = &webboard.PausedDetail{Kind: p.Kind, Code: p.Code, Reason: w.webSecret(p.DisplayReason()), Raw: w.webSecret(p.Detail), Resolutions: w.webSecrets(p.DisplayResolutions())}
		if p.Limit != nil {
			d.Paused.Raw = strings.TrimSpace(d.Paused.Raw + "\n" + w.webSecret(strings.Join(limitLines([]model.Limit{*p.Limit}), "\n")))
		}
	}
	d.Tasks = w.webTaskEvidence(ctx, service, runID, run, "")
	if history := w.manualRunHistory.Load(); history != nil {
		for _, saved := range *history {
			p := saved.panel
			if p.RunID != runID {
				d.Tasks = append(d.Tasks, w.webTaskEvidence(ctx, service, p.RunID, p.run, p.RunID+"/")...)
			}
		}
	}
	return d
}

// webReviewReasons is what a review found, with the independent one's words.
func (w *Workspace) webReviewReasons(r marshal.Review) []string {
	reasons := w.webSecrets(r.Reasons)
	if ind := r.Independent; ind != nil {
		reasons = append(reasons, "Independent review ("+string(ind.Verdict)+"): "+w.webSecret(strings.Join(ind.Reasons, "; ")))
	}
	return reasons
}

func (w *Workspace) webTaskEvidence(ctx context.Context, service *app.MarshalService, runID string, run marshal.Run, prefix string) []webboard.TaskEvidence {
	tasks := make([]webboard.TaskEvidence, 0, len(run.Tasks))
	// Counting the lines of many results must not hold the page; the next read
	// goes on from here.
	counting, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for _, t := range run.Tasks {
		e := webboard.TaskEvidence{Task: prefix + t.PlanTaskID, Title: w.webSecret(t.Title), State: string(t.State), Scope: w.webSecrets(t.Files)}
		e.RetainedPath = retainedTaskEvidencePath(w.workDir, runID, t.PlanTaskID)
		for _, c := range t.Checks {
			e.Checks = append(e.Checks, w.webSecret(c.Command))
		}
		if h, attempt, ok := latestAttempt(ctx, service, runID, t); ok {
			e.HandInAttempt = attempt
			e.StartEffort = w.webSecret(app.MarshalHandInStartEffort(h, runID, t.PlanTaskID))
			e.Changed, e.Base, e.Result = w.webSecrets(h.FilesTouched), h.BaseCommit, h.ResultCommit
			e.ClaimsRefusal = w.webSecret(handInClaimsRefusal(h))
			for _, limit := range h.Limits {
				if limit.Kind != marshal.HandInClaimsLimitKind {
					e.Limits = append(e.Limits, w.webSecrets(limitLines([]model.Limit{limit}))...)
				}
			}
			e.Checks = e.Checks[:0]
			for i, c := range h.CheckResults {
				verdict := "failed"
				if h.CheckDidNotRun(i) {
					verdict = app.HandInCheckNotRun(h, i)
				} else if c.Passed {
					verdict = "passed"
					if h.CheckSkipped(i) {
						verdict = "not run"
					}
				}
				e.Checks = append(e.Checks, w.webSecret(c.Command)+" — "+verdict)
			}
			f := w.taskFigures(counting, h, runID, t.PlanTaskID)
			e.DurationMs, e.OutputTokens, e.ModelMs = f.DurationMs, f.OutputTokens, f.ModelMs
			e.Files, e.Added, e.Removed = f.Files, f.Added, f.Removed
			if h.ResultCommit != "" {
				e.DiffSubject = prefix + t.PlanTaskID + "@" + h.ResultCommit
			}
			if r, err := service.Store.GetMarshalReview(ctx, runID, t.PlanTaskID, attempt); err == nil {
				e.Verdict, e.Reviewer, e.ReviewerModel, e.Reasons = string(r.Value.Verdict), r.Value.Reviewer, r.Value.Model, w.webReviewReasons(r.Value)
			}
			for n := attempt - 1; n > t.EvidenceAttemptBase; n-- {
				if r, err := service.Store.GetMarshalReview(ctx, runID, t.PlanTaskID, n); err == nil {
					e.Earlier = append(e.Earlier, webboard.EarlierReview{Attempt: n, Verdict: string(r.Value.Verdict), Reviewer: r.Value.Reviewer, ReviewerModel: r.Value.Model, Reasons: w.webReviewReasons(r.Value)})
				}
			}
		}
		if t.State != marshal.Merged {
			e.Returned = w.webSecret(service.TaskReturnReason(ctx, runID, t))
		}
		if t.MergeCheckSkipped {
			text := "Merge check not run"
			if len(t.MergeChecksNotRun) > 0 {
				text = "Merge " + vm.CheckOf(t).Line()
			}
			e.Checks = append(e.Checks, w.webSecret(text))
		}
		if hint := app.MarshalChecksHint(t.Checks); hint != "" {
			e.Checks = append(e.Checks, hint)
		}
		if line := t.CheckLine(); line != "" {
			// How the task's check ended when Marshal ran it on the result.
			e.Checks = append(e.Checks, "Marshal: "+w.webSecret(line))
		}
		tasks = append(tasks, e)
	}
	return tasks
}

// webTaskDiff is one page of the retained diff of subject ("task@commit"),
// still the task's latest reviewed result.
func (w *Workspace) webTaskDiff(ctx context.Context, subject, cursor string) (webboard.DiffPart, error) {
	task, commit, ok := strings.Cut(subject, "@")
	service, runID, run := w.webDetailRun(ctx)
	if !ok || service == nil {
		return webboard.DiffPart{}, webboard.ErrStaleDetails
	}
	if selected, id, qualified := strings.Cut(task, "/"); qualified {
		record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, selected)
		if err != nil || record.Value.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
			return webboard.DiffPart{}, webboard.ErrStaleDetails
		}
		runID, run, task = selected, record.Value, id
	}
	for _, t := range run.Tasks {
		if t.PlanTaskID != task {
			continue
		}
		h, _, found := latestAttempt(ctx, service, runID, t)
		if !found || h.ResultCommit != commit {
			return webboard.DiffPart{}, webboard.ErrStaleDetails
		}
		if h.Diff == "" {
			return webboard.DiffPart{Note: "The diff was not retained; inspect commit " + commit + " in the repository."}, nil
		}
		text, limit, err := pageTaskDiff(task, commit, w.webSecret(h.Diff), cursor)
		if err != nil {
			return webboard.DiffPart{}, errors.Join(webboard.ErrStaleDetails, err)
		}
		part := webboard.DiffPart{Text: text}
		if limit != nil {
			part.Next, part.Note = limit.Cursor, limit.Action
		}
		return part, nil
	}
	return webboard.DiffPart{}, webboard.ErrStaleDetails
}

// webRetainedMessages is the project conversation the workspace keeps,
// oldest first. Earlier history is not retained, and the page says so.
func (w *Workspace) webRetainedMessages(context.Context) webboard.Retained {
	state := w.GetUIState()
	r := webboard.Retained{Session: opaque(state.SessionID), Unavailable: "Only the most recent messages are retained here; earlier conversation is not available."}
	for _, m := range state.RecentMessages {
		if r.Base == "" {
			r.Base = opaque(m.ID)
		}
		r.Messages = append(r.Messages, webboard.Message{Role: m.From.String(), Text: w.webSecret(m.Content), At: m.CreatedAt.UTC().Format(time.RFC3339)})
	}
	return r
}
