package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// OwnerSequenceTask binds a saved step to the plan and task the owner saw.
type OwnerSequenceTask struct {
	PlanID, Digest, Commit string
	PlanVersion            int64
	Attempt                int
	Reviewer               string `json:",omitempty"`
	// DirectMerge records a merge with no review step for that task in the order.
	DirectMerge bool `json:",omitempty"`
}

func (b OwnerSequenceTask) Matches(run marshal.Run, task marshal.Task, stage string) bool {
	if b.PlanID != run.PlanID || b.PlanVersion != run.PlanVersion || b.Digest == "" {
		return false
	}
	switch stage {
	case "build":
	case "review":
		if b.Reviewer != "" {
			task = task.HandInSnapshot()
		}
	case "merge":
		if task.State != marshal.Accepted && !(b.DirectMerge && task.State == marshal.HandedIn) ||
			task.ResultCommit != b.Commit || MarshalReviewAttempt(task) != b.reviewAttempt(task) {
			return false
		}
		// A successful review changes the task's state from handed in to accepted.
		task = task.HandInSnapshot()
	default:
		return false
	}
	if b.reviewAttempt(task) == b.Attempt+1 {
		task.EvidenceAttemptBase--
	}
	return b.Digest == TaskCommandDigest(task)
}

// A second review keeps the original evidence immutable. Only the same
// hand-in, with its evidence slot advanced once, belongs to this order.
func (b OwnerSequenceTask) reviewAttempt(task marshal.Task) int {
	if b.Reviewer != "" && task.ResultCommit == b.Commit && task.EvidenceAttemptBase > 0 && MarshalReviewAttempt(task) == b.Attempt+1 {
		original := task.HandInSnapshot()
		original.EvidenceAttemptBase--
		if TaskCommandDigest(original) == b.Digest {
			return b.Attempt + 1
		}
	}
	return b.Attempt
}

func (b OwnerSequenceTask) acceptsReviewer(review marshal.Review) bool {
	return b.Reviewer == "" || review.Reviewer == "marshal:"+b.Reviewer
}

type ownerSequenceTaskKey struct{}

func WithOwnerSequenceTask(ctx context.Context, binding OwnerSequenceTask) context.Context {
	return context.WithValue(ctx, ownerSequenceTaskKey{}, binding)
}

func IsOwnerSequenceTask(ctx context.Context) bool {
	_, ok := ctx.Value(ownerSequenceTaskKey{}).(OwnerSequenceTask)
	return ok
}

// OwnerSequenceReview reads the recorded verdict for the bound hand-in,
// including an advisory return whose task is still in HandedIn.
func (r *Runtime) OwnerSequenceReview(ctx context.Context, runID, taskID string, b OwnerSequenceTask) (string, bool, error) {
	line, accepted, _, err := r.OwnerSequenceReviewAttempt(ctx, runID, taskID, b)
	return line, accepted, err
}

// OwnerSequenceReviewAttempt returns the exact evidence slot read with the verdict.
func (r *Runtime) OwnerSequenceReviewAttempt(ctx context.Context, runID, taskID string, b OwnerSequenceTask) (string, bool, int, error) {
	if b.Reviewer != "" {
		record, err := r.store.GetMarshalRun(ctx, r.ProjectID(), runID)
		if err != nil {
			return "", false, 0, err
		}
		i := taskIndex(record.Value, taskID)
		if i < 0 {
			return "", false, 0, model.ErrNotFound
		}
		b.Attempt = b.reviewAttempt(record.Value.Tasks[i])
	}
	line, accepted, err := r.ownerSequenceVerdict(ctx, runID, taskID, b)
	return line, accepted, b.Attempt, err
}

func (r *Runtime) ownerSequenceVerdict(ctx context.Context, runID, taskID string, b OwnerSequenceTask) (line string, accepted bool, err error) {
	verdict, err := r.store.GetMarshalReview(ctx, runID, taskID, b.Attempt)
	if errors.Is(err, model.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	h, err := r.store.GetMarshalHandIn(ctx, runID, taskID, b.Attempt)
	if err != nil {
		return "", false, err
	}
	if h.Value.ResultCommit != b.Commit {
		return "", false, model.ErrConflict
	}
	// Read the task state after the verdict to account for reviews that commit
	// between the sequence's run snapshot and its verdict lookup.
	record, err := r.store.GetMarshalRun(ctx, r.ProjectID(), runID)
	if err != nil {
		return "", false, err
	}
	i := taskIndex(record.Value, taskID)
	if i < 0 {
		return "", false, model.ErrNotFound
	}
	state := record.Value.Tasks[i].State
	review := verdict.Value
	if !b.acceptsReviewer(review) {
		return "", false, nil
	}
	if b.Reviewer != "" {
		defer func() {
			if line != "" && err == nil {
				line = reviewProviderConfirmation(b.Reviewer) + line
			}
		}()
	}
	switch review.Verdict {
	case marshal.VerdictAccept, marshal.VerdictReturn, marshal.VerdictEscalate, marshal.VerdictReassign:
	default:
		return "", false, nil
	}
	if review.Verdict == marshal.VerdictAccept && (review.Independent == nil || review.Independent.Verdict == marshal.VerdictAccept) &&
		(state == marshal.Accepted || state == marshal.Merged) {
		return "Review accepted " + taskID + ".", true, nil
	}
	returns, err := readMarshalReviewReturns(ctx, r.store, runID)
	if err != nil {
		return "", false, err
	}
	if returned := returns[taskID]; returned != nil && returned.Attempt == b.Attempt {
		return fmt.Sprintf("Review of %s by %s did not accept the hand-in. %s", taskID, returned.Reviewer, returned.Reason), false, nil
	}
	return manualReviewReply(taskID, review.Verdict, state, manualAdviceReasons(review)), false, nil
}

func reviewProviderConfirmation(provider string) string {
	return "Reviewing with " + ProviderDisplayName(provider) + " as you asked. By default, Marshal prefers a different provider from the worker.\n"
}
