package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

// MarshalTaskReport is what task_get tells the Marshal chat about a task of a
// Marshal run: the worker's and the reviewer's own words and their attempts.
type MarshalTaskReport struct {
	RunID          string                       `json:"run_id"`
	Attempt        int                          `json:"attempt"` // current attempt of the task
	HandInAttempt  int                          `json:"hand_in_attempt,omitempty"`
	WorkerSaid     string                       `json:"worker_said,omitempty"`
	Checks         []string                     `json:"checks,omitempty"` // "cmd (exit N)"
	Review         *MarshalTaskReviewReport     `json:"review,omitempty"`
	ReviewRequests []MarshalReviewRequestReport `json:"review_requests,omitempty"`
	// Interrupted says that Marshal ended before the newest build did.
	Interrupted  string               `json:"build_interrupted,omitempty"`
	ModelWait    string               `json:"model_wait,omitempty"`
	ReviewWait   *marshal.ReviewWait  `json:"review_wait,omitempty"`
	ReviewReturn *MarshalReviewReturn `json:"review_return,omitempty"`
	Report       string               `json:"report"` // the same, as plain sentences
}

// MarshalReviewRequestReport records what happened to an owner-requested review.
type MarshalReviewRequestReport struct {
	Status  string `json:"status"`
	Outcome string `json:"outcome,omitempty"`
}

// MarshalTaskReviewReport is the newest stored review of a task.
type MarshalTaskReviewReport struct {
	Attempt    int      `json:"attempt"`
	Verdict    string   `json:"verdict"`
	Reviewer   string   `json:"reviewer"`
	Reasons    []string `json:"reasons"`
	AdviceOnly bool     `json:"advice_only"`        // marshal.ManualSafeguardsOptional && run is Manual
	Current    bool     `json:"of_current_hand_in"` // Attempt == HandInAttempt
}

// ownerRebuildReason is the marker the owner's rebuild order stores as the
// review of a hand-in nobody reviewed (marshal_manual_run.go); it is not a
// review.
const ownerRebuildReason = "the owner ordered another build"

// MarshalTaskReport reads the task's newest hand-in and review. A lookup
// error is reported in Report; it never fails the caller.
func (r *Runtime) MarshalTaskReport(ctx context.Context, runID string, run marshal.Run, t marshal.Task) MarshalTaskReport {
	rep := MarshalTaskReport{RunID: runID, Attempt: slotAttempt(t), ReviewWait: t.RequestedReviewWait(MarshalReviewAttempt(t))}
	if p := run.Pause; p != nil && (p.TaskID == "" || p.TaskID == t.PlanTaskID) && strings.HasPrefix(p.Reason, NoStrongModel) {
		rep.ModelWait = firstNonEmpty(p.Detail, p.Reason)
	}
	if w := rep.ReviewWait; w != nil && strings.HasPrefix(w.Reason, NoStrongModel) {
		rep.ModelWait = w.Reason
	}
	var problems []string
	st := r.Store()
	returns, err := r.MarshalReviewReturns(ctx, runID)
	if err != nil {
		problems = append(problems, "The return history could not be read: "+manualBuildText(err.Error(), 300)+".")
	} else {
		rep.ReviewReturn = returns[t.PlanTaskID]
	}
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		attempts, err := st.ManualAttempts(ctx, r.ProjectID(), runID)
		if err != nil {
			problems = append(problems, "The review requests could not be read: "+reviewErrorText(err)+".")
		}
		if cut := marshal.InterruptedBuild(t, attempts); cut != nil {
			rep.Interrupted = "The build was interrupted: build it again."
			if cut.Outcome == marshal.ManualStopped {
				rep.Interrupted = "The owner stopped the build. It is built again when the owner says so."
			}
			if t.State == marshal.Dispatched {
				rep.Interrupted = "The build was interrupted; Marshal cannot tell whether its worker ended."
			}
			if reply, finished := cut.KeptReply(); finished {
				rep.Interrupted += " Its worker had finished before Marshal ended; its last reply, not checked: " + manualBuildText(firstNonEmpty(reply, "none"), 500)
			}
			if kept := cut.KeptCheckout(); kept != "" {
				rep.Interrupted += " Its files are kept in " + r.fromProjectRoot(kept) + "."
			}
		}
		for _, a := range attempts {
			if a.Stage != "review" || a.TaskID != t.PlanTaskID {
				continue
			}
			request := MarshalReviewRequestReport{Status: "finished", Outcome: manualBuildText(a.Outcome, 500)}
			if a.Finished.IsZero() {
				switch {
				case !a.Deadline.IsZero() && time.Now().After(a.Deadline):
					request.Status = "deadline passed"
				case a.Phase == marshal.ManualReviewQueued:
					request.Status = "queued"
				default:
					request.Status = "running"
				}
			}
			rep.ReviewRequests = append(rep.ReviewRequests, request)
			if len(rep.ReviewRequests) == 8 {
				break
			}
		}
	}
	var hand marshal.HandIn
	for a := rep.Attempt; a >= 1; a-- {
		rec, err := st.GetMarshalHandIn(ctx, runID, t.PlanTaskID, a)
		if err == nil {
			hand, rep.HandInAttempt = rec.Value, a
			break
		}
		if !errors.Is(err, model.ErrNotFound) {
			problems = append(problems, "The hand-in could not be read: "+manualBuildText(err.Error(), 300)+".")
			break
		}
	}
	if t.MergeCheckSkipped {
		text := "Merge check not run"
		if len(t.MergeChecksNotRun) > 0 {
			text += ": " + strings.Join(t.MergeChecksNotRun, "; ")
		}
		rep.Checks = append(rep.Checks, text)
	}
	if rep.HandInAttempt > 0 {
		for i := len(hand.Claims) - 1; i >= 0; i-- {
			if said := manualBuildText(hand.Claims[i], 4000); strings.TrimSpace(said) != "" {
				rep.WorkerSaid = said
				break
			}
		}
		start := len(hand.RuntimeObserved) - len(hand.CheckResults)
		if start >= 0 {
			for i, check := range hand.CheckResults {
				if record := hand.RuntimeObserved[start+i]; record.Command == check.Command {
					text := fmt.Sprintf("%s (exit %d)", manualBuildText(check.Command, 200), record.ExitCode)
					if record.CheckSkipped() {
						text = "check not run: " + text
					} else if record.CheckCouldNotRun() {
						_, reason := classifyCheck(record, driver.DefaultCheckTimeout)
						text = "check not run: " + text + ": " + reason
					}
					rep.Checks = append(rep.Checks, text)
				}
			}
		}
	}
	for a := rep.Attempt; a >= 1; a-- {
		rec, err := st.GetMarshalReview(ctx, runID, t.PlanTaskID, a)
		if err == nil {
			if returned := rep.ReviewReturn; returned != nil && returned.Attempt == a && !returned.ownerRebuild {
				rep.Review = &MarshalTaskReviewReport{Attempt: a, Verdict: string(marshal.VerdictReturn),
					Reviewer: returned.Reviewer, Reasons: []string{returned.Reason}, AdviceOnly: returned.AdviceOnly, Current: a == rep.HandInAttempt}
				break
			}
			if len(rec.Value.Reasons) == 1 && rec.Value.Reasons[0] == ownerRebuildReason && rec.Value.Independent == nil {
				continue
			}
			reviewer, rawReasons := decidingReviewReasons(rec.Value)
			verdict := rec.Value.Verdict
			if rec.Value.Independent != nil && verdict == marshal.VerdictAccept && rec.Value.Independent.Verdict != marshal.VerdictAccept {
				verdict = marshal.VerdictReturn
			}
			var reasons []string
			for _, reason := range rawReasons {
				reasons = append(reasons, manualBuildText(reason, 4000))
			}
			rep.Review = &MarshalTaskReviewReport{
				Attempt:    a,
				Verdict:    string(verdict),
				Reviewer:   manualBuildText(reviewer, 200),
				Reasons:    reasons,
				AdviceOnly: marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual,
				Current:    a == rep.HandInAttempt,
			}
			break
		}
		if !errors.Is(err, model.ErrNotFound) {
			problems = append(problems, "The review could not be read: "+manualBuildText(err.Error(), 300)+".")
			break
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s is %s, attempt %d.", t.PlanTaskID, t.State, rep.Attempt)
	if t.State == marshal.Merged && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		if run.State == marshal.Closed {
			b.WriteString(" The work was delivered")
			if branch := strings.TrimPrefix(run.TargetRef, "refs/heads/"); branch != "" {
				b.WriteString(" to " + manualBuildText(branch, 200))
			}
			b.WriteString(".")
			if o := run.DeliveredOverCheck; o != nil {
				b.WriteString(manualOverCheckText(*o))
			} else if ManualDeliveryNotice(ctx, st, r.ProjectID(), runID, run) == ManualDeliveryCheckWarning {
				b.WriteString(" Marshal has no passing final check for this delivery. Marshal cannot run the final check after delivery: run your project's own checks on the delivered commit to verify it.")
			}
		} else {
			b.WriteString(" The task is merged into the run branch and delivery is still pending.")
		}
	}
	if rep.Interrupted != "" {
		b.WriteString(" " + rep.Interrupted)
	}
	if rep.HandInAttempt == 0 {
		b.WriteString(" No hand-in is recorded yet.")
	} else {
		if rep.WorkerSaid != "" {
			fmt.Fprintf(&b, " The worker said (attempt %d): %s", rep.HandInAttempt, rep.WorkerSaid)
			if !strings.HasSuffix(rep.WorkerSaid, ".") {
				b.WriteString(".")
			}
		}
		if len(rep.Checks) > 0 {
			b.WriteString(" Checks: " + strings.Join(rep.Checks, ", ") + ".")
		}
	}
	if returned := rep.ReviewReturn; returned != nil && (rep.Review == nil || rep.Review.Attempt != returned.Attempt) {
		b.WriteString(" Latest return: " + returned.Summary)
	}
	if rv := rep.Review; rv == nil {
		b.WriteString(" No review is recorded for this task.")
	} else {
		kind := ""
		if rv.AdviceOnly {
			kind = " (advice only)"
		}
		fmt.Fprintf(&b, " Review of attempt %d by %s%s: %s.", rv.Attempt, rv.Reviewer, kind, rv.Verdict)
		if len(rv.Reasons) > 0 {
			b.WriteString(" The review said: " + strings.Join(rv.Reasons, "; "))
			if !strings.HasSuffix(rv.Reasons[len(rv.Reasons)-1], ".") {
				b.WriteString(".")
			}
		}
		if !rv.Current {
			b.WriteString(" That review judged an earlier build than the current hand-in.")
		}
	}
	if rep.ModelWait != "" && rep.ReviewWait == nil {
		b.WriteString(" " + rep.ModelWait)
	}
	if rep.ReviewWait != nil {
		b.WriteString(" " + rep.ReviewWait.Description() + ".")
	} else if len(rep.ReviewRequests) > 0 {
		request := rep.ReviewRequests[0]
		b.WriteString(" Latest review request: " + firstNonEmpty(request.Outcome, request.Status) + ".")
	}
	for _, p := range problems {
		b.WriteString(" " + p)
	}
	rep.Report = b.String()
	return rep
}

// fromProjectRoot shortens a path inside the project.
func (r *Runtime) fromProjectRoot(path string) string {
	if rel, err := filepath.Rel(r.ProjectRoot(), path); err == nil && filepath.IsLocal(rel) {
		return rel
	}
	return path
}
