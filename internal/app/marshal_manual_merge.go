package app

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

type ownerCheckedMergeKey struct{}

// ManualCheckedMerge identifies the exact hand-in the owner's merge can use.
type ManualCheckedMerge struct {
	Attempt int
	Warning string
	base    string
}

// ReadManualCheckedMerge supplies the same offer to both Boards and the owner
// command. A return increments the counter before another hand-in exists, so
// look one attempt back and bind its saved hand-in to the current result.
func ReadManualCheckedMerge(ctx context.Context, st *store.Store, runID string, task marshal.Task) (ManualCheckedMerge, error) {
	if !task.OwnerCheckedMergeEligible() {
		return ManualCheckedMerge{}, nil
	}
	attempt := MarshalReviewAttempt(task)
	returned := task.State != marshal.HandedIn && task.State != marshal.Accepted
	if returned {
		attempt--
	}
	if attempt <= task.EvidenceAttemptBase {
		return ManualCheckedMerge{}, nil
	}
	h, err := st.GetMarshalHandIn(ctx, runID, task.PlanTaskID, attempt)
	if errors.Is(err, model.ErrNotFound) {
		return ManualCheckedMerge{}, nil
	}
	if err != nil {
		return ManualCheckedMerge{}, err
	}
	if h.Value.ResultCommit != task.ResultCommit {
		return ManualCheckedMerge{}, nil
	}

	option := ManualCheckedMerge{Attempt: attempt, base: h.Value.BaseCommit}
	review, err := st.GetMarshalReview(ctx, runID, task.PlanTaskID, attempt)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return ManualCheckedMerge{}, err
	}
	var reviewReturned bool
	if err == nil {
		r := review.Value
		reviewReturned = r.Verdict == marshal.VerdictReturn || r.Verdict == marshal.VerdictReassign || r.Verdict == marshal.VerdictEscalate ||
			r.Independent != nil && r.Independent.Verdict != marshal.VerdictAccept
	}
	prefix := "The review returned this hand-in"
	reasons := manualAdviceReasons(review.Value)
	if returned || reviewReturned {
		history, err := st.MarshalDecisions(ctx, runID)
		if err != nil {
			return ManualCheckedMerge{}, err
		}
		// The review row is also used for runtime refusals and owner returns.
		// Use the return decision to tell the owner which one happened.
		for i := len(history) - 1; i >= 0; i-- {
			e := history[i]
			if e.TaskID != task.PlanTaskID || e.Data["return_attempt"] != strconv.Itoa(attempt) {
				continue
			}
			if decision := reviewReturnFromEvent(e); decision != nil {
				option.Warning = decision.Summary
				return option, nil
			}
			switch e.Type {
			case events.EventTypeMarshalTaskReturned, events.EventTypeMarshalTaskReassigned, events.EventTypeMarshalEscalated:
				if e.Data["returned_by"] != nil || e.Data["owner_rebuild"] == true {
					prefix, reviewReturned = "You returned this hand-in", false
				} else if reason, _ := e.Data["merge_refused"].(string); reason != "" {
					prefix, reasons = "An earlier merge was refused", []string{plainMergeRefusal(reason)}
				} else if e.Data["gate"] != nil {
					reviewReturned = true
					if review.Value.Verdict == marshal.VerdictAccept &&
						(review.Value.Independent == nil || review.Value.Independent.Verdict == marshal.VerdictAccept) {
						if reason, _ := e.Data["review_return_reason"].(string); reason != "" {
							reasons = []string{reason}
						} else {
							for _, reason := range review.Value.Reasons {
								if strings.HasPrefix(reason, "acceptance refused by the completion gate") {
									reasons = []string{reason}
									break
								}
							}
						}
					}
				}
			}
			break
		}
		if prefix == "The review returned this hand-in" && !reviewReturned {
			prefix = "This hand-in was returned"
		}
	}
	if returned || reviewReturned {
		option.Warning = manualMergeWarning(prefix, reasons)
	}
	return option, nil
}

func manualMergeWarning(prefix string, reasons []string) string {
	for _, reason := range reasons {
		if line := manualOneLine(manualBuildText(redactWorkerDiagnostic(reason), 400)); line != "" {
			return prefix + ". " + line
		}
	}
	return prefix
}
