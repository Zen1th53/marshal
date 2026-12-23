package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

const reviewReturnNoticeKey = "review_return_notice"

// MarshalReviewReturn describes the decision that sent a hand-in back or
// advised changes in Manual mode.
type MarshalReviewReturn struct {
	RunID        string `json:"run_id"`
	TaskID       string `json:"task_id"`
	Attempt      int    `json:"attempt"`
	State        string `json:"state"`
	Reviewer     string `json:"reviewer"`
	Reason       string `json:"reason"`
	Summary      string `json:"summary"`
	AdviceOnly   bool   `json:"advice_only,omitempty"`
	ownerRebuild bool
}

// applyCheckEvidenceRule is shared by the primary and independent reviews.
func applyCheckEvidenceRule(review *marshal.Review, task marshal.Task, h marshal.HandIn) {
	if (review.Verdict != marshal.VerdictReturn && review.Verdict != marshal.VerdictReassign && review.Verdict != marshal.VerdictEscalate) ||
		!review.CheckEvidenceOnly ||
		review.BrokenCheck != "" || review.MissingTask != "" || review.MissingPath != "" ||
		len(review.ArchitectureMismatches) > 0 ||
		(review.ArchitectureVerdict != "" && review.ArchitectureVerdict != "conforms") {
		return
	}
	met, total, _ := marshal.CriteriaMet(task, h)
	if len(task.Checks) == 0 || met != total {
		return
	}
	skipped := false
	notRun := handInChecksNotRun(h)
	var refs []string
	for _, check := range task.Checks {
		passed := false
		for i, result := range h.CheckResults {
			if result.MatchesCheck(check, h) {
				skipped = skipped || h.CheckSkipped(i)
				if !result.Passed && (marshal.NotRunCheckBlocks || !h.CheckDidNotRun(i)) {
					return
				}
				passed = true
			}
		}
		if !passed {
			return
		}
		refs = append(refs, "check:"+check.Command)
	}
	review.Verdict = marshal.VerdictAccept
	review.Reasons = []string{"Marshal's runtime checks passed on the hand-in."}
	if skipped {
		review.Reasons = []string{"Runtime checks exited successfully. Some tests were not run."}
	}
	if len(notRun) > 0 {
		// The note that names them follows with the verdict.
		review.Reasons = []string{"No check failed on the hand-in, and not every check ran."}
	}
	for _, ref := range refs {
		if !slices.Contains(review.EvidenceRefs, ref) {
			review.EvidenceRefs = append(review.EvidenceRefs, ref)
		}
	}
}

// runtimeReviewFailure uses the runtime record paired with the failed result.
// A check that could not run is a failure only where NotRunCheckBlocks.
func runtimeReviewFailure(task marshal.Task, h marshal.HandIn) string {
	start := len(h.RuntimeObserved) - len(h.CheckResults)
	for i, result := range h.CheckResults {
		if result.Passed || !slices.ContainsFunc(task.Checks, func(check marshal.Check) bool {
			return result.MatchesCheck(check, h)
		}) {
			continue
		}
		command := manualBuildText(result.Command, 200)
		if start >= 0 {
			record := h.RuntimeObserved[start+i]
			if h.CheckDidNotRun(i) && !marshal.NotRunCheckBlocks {
				continue
			}
			if record.Command == result.Command {
				state, line := classifyCheck(record, driver.DefaultCheckTimeout)
				switch state {
				case marshal.OwnerCheckFailed:
					return fmt.Sprintf("Runtime check %s failed (exit %d): %s", command, record.ExitCode, line)
				case marshal.OwnerCheckNotRun:
					return fmt.Sprintf("Runtime check %s was not run: %s", command, line)
				}
			}
		}
		return "Runtime check did not pass: " + command
	}
	return ""
}

func decidingReviewReasons(review marshal.Review) (string, []string) {
	if independent := review.Independent; review.Verdict == marshal.VerdictAccept && independent != nil && independent.Verdict != marshal.VerdictAccept {
		return independent.Reviewer, independent.Reasons
	}
	return review.Reviewer, review.Reasons
}

func reviewReturnReasons(reasons []string) []string {
	var out []string
	for _, reason := range reasons {
		if reason = strings.TrimSpace(reason); reason != "" {
			out = append(out, reason)
		}
	}
	if len(out) == 0 {
		return []string{"the review did not accept the hand-in"}
	}
	return out
}

func setReviewReturn(data map[string]any, taskID string, attempt int, reviewer string, reasons []string, adviceOnly bool) {
	reviewer = firstNonEmpty(manualBuildText(reviewer, 200), "Marshal")
	reason := strings.Join(reasons, "; ")
	line := "Task " + taskID + " was returned by " + reviewer
	if adviceOnly {
		line = "Review of " + taskID + " by " + reviewer + " advises changes"
	}
	data["review_returned_by"] = reviewer
	data["return_attempt"] = strconv.Itoa(attempt)
	data["reason"] = reason
	data["return_reasons"] = reasons
	var text strings.Builder
	text.WriteString(line)
	text.WriteByte('.')
	for _, reason := range reasons {
		text.WriteByte(' ')
		text.WriteString(reason)
		if !strings.HasSuffix(reason, ".") && !strings.HasSuffix(reason, "!") && !strings.HasSuffix(reason, "?") {
			text.WriteByte('.')
		}
	}
	data[reviewReturnNoticeKey] = manualBuildText(manualOneLine(text.String()), 500)
}

func reviewReturnFromEvent(e events.Event) *MarshalReviewReturn {
	summary := ReviewReturnNotice(e)
	if summary == "" {
		return nil
	}
	reviewer, _ := e.Data["review_returned_by"].(string)
	attempt, _ := e.Data["return_attempt"].(string)
	n, _ := strconv.Atoi(attempt)
	reason, _ := e.Data["reason"].(string)
	ownerRebuild, _ := e.Data["owner_rebuild"].(bool)
	return &MarshalReviewReturn{RunID: e.RunID, TaskID: e.TaskID, Attempt: n, State: TaskNoticeReviewReturned, Reviewer: reviewer,
		Reason: manualBuildText(reason, runNoticeDetailLimit), Summary: summary,
		AdviceOnly: e.Type == events.EventTypeMarshalReviewAdvisedChanges, ownerRebuild: ownerRebuild}
}

func (s *MarshalService) unrecordedReview(ctx context.Context, runID, taskID string, attempt int, review marshal.Review) (*marshal.Review, error) {
	_, err := s.Store.GetMarshalReview(ctx, runID, taskID, attempt)
	if errors.Is(err, model.ErrNotFound) {
		return &review, nil
	}
	return nil, err
}

func (s *MarshalService) saveManualReviewReturn(ctx context.Context, runID string, run marshal.Run, revision int64, taskID string, attempt int, review marshal.Review, data map[string]any) error {
	firstReview, err := s.unrecordedReview(ctx, runID, taskID, attempt, review)
	if err != nil {
		return err
	}
	if firstReview == nil {
		// An older path may already have stored a review for this attempt.
		// Allow a missing notice to be recorded once.
		history, err := s.Store.MarshalDecisions(ctx, runID)
		if err != nil {
			return err
		}
		for _, event := range history {
			if event.Type == events.EventTypeMarshalReviewAdvisedChanges && event.TaskID == taskID && event.Data["return_attempt"] == strconv.Itoa(attempt) {
				return nil
			}
		}
	}
	if note := storedSameReviewModelNote(review); note != "" {
		data[acceptedReviewNotesKey] = []string{note}
	}
	event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalReviewAdvisedChanges, data)
	if err != nil {
		return err
	}
	return s.saveCommandResult(ctx, runID, run, revision, &event, nil, attempt, firstReview)
}

// ReviewReturnNotice projects the durable decision into both Boards.
func ReviewReturnNotice(e events.Event) string {
	summary, _ := e.Data[reviewReturnNoticeKey].(string)
	return summary
}

// MarshalReviewReturns reads the most recent return of each task in the run.
func (r *Runtime) MarshalReviewReturns(ctx context.Context, runID string) (map[string]*MarshalReviewReturn, error) {
	return readMarshalReviewReturns(ctx, r.Store(), runID)
}

func readMarshalReviewReturns(ctx context.Context, st *store.Store, runID string) (map[string]*MarshalReviewReturn, error) {
	history, err := st.MarshalDecisions(ctx, runID)
	if err != nil {
		return nil, err
	}
	returns := make(map[string]*MarshalReviewReturn)
	for _, event := range history {
		if returned := reviewReturnFromEvent(event); returned != nil {
			returns[event.TaskID] = returned
		}
	}
	return returns, nil
}
