package app

import (
	"context"
	"errors"
	"strconv"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// ManualBuiltUnreviewed reports that task's current hand-in was built and
// nobody reviewed it since, with the words to tell the owner instead of
// building it again.
func (s *MarshalService) ManualBuiltUnreviewed(ctx context.Context, runID, taskID string) (string, bool) {
	run, err := s.Snapshot(ctx, runID)
	if err != nil {
		return "", false
	}
	i := taskIndex(run, taskID)
	if i < 0 || run.Tasks[i].State != marshal.HandedIn {
		return "", false
	}
	attempt := slotAttempt(run.Tasks[i])
	if row, err := s.Store.GetMarshalReview(ctx, runID, taskID, attempt); err == nil {
		if row.Value.Reviewer == s.Reviewer {
			return "", false
		}
	} else if !errors.Is(err, model.ErrNotFound) {
		return "", false
	}
	commit, detail := "", ""
	if row, err := s.Store.GetMarshalHandIn(ctx, runID, taskID, attempt); err == nil {
		commit = row.Value.ResultCommit
		detail = workerReason(row.Value) + observedCheckExits(row.Value)
	}
	if len(commit) > 7 {
		commit = commit[:7]
	}
	text := taskID + " is already built (attempt " + strconv.Itoa(attempt)
	if commit != "" {
		text += ", commit " + commit
	}
	text += ") and nothing was reviewed since, so no new build was started." + detail +
		". Next: " + manualMergeEffect(run, taskID) + " (" + manualNext("merge", taskID) + "); a review first is optional (" + manualNext("review", taskID) +
		"). To build it again anyway, say: build " + taskID + " again."
	return text, true
}
