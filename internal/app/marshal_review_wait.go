package app

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/usage"
)

type requestedReviewKey struct{}

func requestedReview(ctx context.Context) bool {
	requested, _ := ctx.Value(requestedReviewKey{}).(bool)
	return requested
}

type reviewStartError struct {
	wait  marshal.ReviewWait
	cause error
	// limit marks a provider or model without limit, so the owner is asked;
	// fromModel and toModel name a change of model on the same provider.
	limit              bool
	fromModel, toModel string
}

func (e *reviewStartError) Error() string { return e.wait.Provider + ": " + e.wait.Detail() }
func (e *reviewStartError) Unwrap() error { return e.cause }

func reviewUnavailable(provider, reason string, reset time.Time, cause error) *reviewStartError {
	return &reviewStartError{
		wait:  marshal.ReviewWait{Provider: provider, Reason: redactWorkerDiagnostic(reason), ResetAt: reset},
		cause: cause,
	}
}

// reviewClosedReason is why a review that Marshal's own end cut off has no
// verdict. Nothing is wrong with the hand-in or the reviewer.
const reviewClosedReason = "Marshal was closed while it ran"

// reviewCouldNotRun opens the reason of a review that failed by itself.
const reviewCouldNotRun = "could not run: "

// ReviewCutOff reports whether a requested review was only stopped, by Marshal
// closing, the owner or a deadline. It can simply be asked for again; another
// provider is no remedy, because none refused or failed.
func ReviewCutOff(w marshal.ReviewWait) bool {
	return !w.Superseded && w.Provider == "" && !strings.HasPrefix(w.Reason, NoStrongModel) && !strings.HasPrefix(w.Reason, reviewCouldNotRun)
}

// ErrMarshalClosing is the cause a running Manual step's context carries when
// Marshal itself is closing, as opposed to the owner's stop or a deadline.
var ErrMarshalClosing error = marshalClosing{}

type marshalClosing struct{}

func (marshalClosing) Error() string        { return "Marshal was closed" }
func (marshalClosing) Is(target error) bool { return target == context.Canceled }

// recordClosedReview says on the task that its review ended with the process
// that ran it, when the hand-in still waits for that review.
func (s *MarshalService) recordClosedReview(ctx context.Context, a marshal.ManualAttempt) error {
	run, _, err := s.load(ctx, a.RunID)
	if err != nil {
		return err
	}
	i := taskIndex(run, a.TaskID)
	if i < 0 || run.State == marshal.Closed || run.Operation != nil || run.Tasks[i].State != marshal.HandedIn || run.Tasks[i].ResultCommit == "" {
		return nil
	}
	_, err = s.recordRequestedReviewWait(ctx, a.RunID, a.TaskID, TaskCommandDigest(run.Tasks[i]), marshal.ReviewWait{Reason: reviewClosedReason})
	return err
}

var handInReviewProviders = []string{"codex", "claude", "agy", "opencode"}

// reviewAdmission uses the same launch eligibility for routing and for the
// choices on the Boards. A selected model is checked again at launch.
func (r *Runtime) reviewAdmission(settings marshal.Settings, provider, modelID string) *reviewStartError {
	switch {
	case !settings.ProviderEnabled(provider):
		return reviewUnavailable(provider, "switched off in project settings", time.Time{}, model.ErrUnavailable)
	case !r.reviewProviderHasRoom(provider, modelID):
		return r.reviewRoomError(provider, modelID)
	}
	if _, err := exec.LookPath(provider); err != nil {
		return reviewUnavailable(provider, "cannot start: "+reviewErrorText(err), time.Time{}, err)
	}
	return nil
}

func reviewErrorText(err error) string {
	return strings.Join(strings.Fields(manualBuildText(redactWorkerDiagnostic(err.Error()), 360)), " ")
}

func (r *Runtime) reviewRoomError(provider, modelID string) *reviewStartError {
	reason, reset, limit := "at its limit", time.Time{}, true
	if failure, failed := machineCheckFailure(provider); failed {
		return reviewUnavailable(provider, "cannot start: "+failure, reset, model.ErrUnavailable)
	}
	if r != nil && r.ProviderCheckSnapshot(provider).Auth.Status == AuthStatusNotSignedIn {
		return reviewUnavailable(provider, "cannot start: sign-in required", reset, model.ErrUnavailable)
	}
	now := time.Now()
	healthKey := provider
	if r != nil {
		var q usage.Quota
		if provider == "agy" {
			q = r.agyQuota(now)
			if q.Reason == usage.ReasonNotSignedIn {
				return reviewUnavailable(provider, "cannot start: sign-in required", reset, model.ErrUnavailable)
			}
			if family := q.AgyFamily(modelID); modelID != "" && family != "" {
				healthKey = agyGroupHealthKey(family)
			}
		} else if polling := r.pollingService.Load(); polling != nil {
			q, _ = usage.DispatchQuota(polling.Quotas(), provider)
		}
		w, known := q.BindingAt(now)
		if modelID != "" {
			w, known = q.ModelBindingAt(modelID, now)
		} else if provider == "agy" {
			w, known = q.AgyBindingAt("", now)
			if !known {
				w, known = q.ModelBindingAt(usage.UsedModel("agy", ""), now)
			}
		}
		if known && w.LeftPercent <= 0 && w.ResetsAt.After(now) {
			reset = w.ResetsAt
		}
	}
	if until, detail, _ := providerHealth.CooldownUntil(healthKey); until.After(now) {
		// The health cache also stores fallback cooldowns. Only report a
		// reset time if the provider supplied one.
		if marked := providerHealth.MarkedAt(healthKey); !marked.IsZero() {
			if wait, parsed := parseCooldownFound(detail, marked); parsed {
				reset = marked.Add(wait)
			}
		}
		if providerLimitReason([]byte(detail)) == "" {
			reason = "cannot start: " + manualBuildText(detail, 240)
			limit = !strings.HasPrefix(detail, "infrastructure failure") && strings.Contains(strings.ToLower(detail), "limit")
		}
	}
	refusal := reviewUnavailable(provider, reason, reset, model.ErrUnavailable)
	refusal.limit = limit
	return refusal
}

// recordReviewLimitAsk asks the owner about a requested review whose provider
// or model has no limit left.
func (s *MarshalService) recordReviewLimitAsk(ctx context.Context, runID, taskID string, blocked *reviewStartError) error {
	ask := marshal.LimitAsk{From: blocked.wait.Provider, FromModel: blocked.fromModel, ResetAt: blocked.wait.ResetAt}
	if blocked.toModel != "" {
		ask.To, ask.ToModel = ask.From, blocked.toModel
	} else if s.runtime != nil {
		for _, provider := range s.runtime.ReviewProviderOptions(ctx) {
			if provider != ask.From {
				ask.To = provider
				break
			}
		}
	}
	return s.recordLimitAsk(ctx, runID, taskID, "review", ask)
}

// ReviewProviderOptions reads current settings and admission facts, without
// launching providers. Every review rechecks them when the owner requests it.
func (r *Runtime) ReviewProviderOptions(ctx context.Context) []string {
	record, err := r.store.GetMarshalSettings(ctx, r.ProjectID())
	if err != nil {
		return nil
	}
	var options []string
	for _, provider := range handInReviewProviders {
		if r.reviewAdmission(record.Value, provider, "") == nil {
			options = append(options, provider)
		}
	}
	return options
}

// clearReviewWait runs under the run writer and clears the reviewed hand-in’s notice.
func (s *MarshalService) clearReviewWait(ctx context.Context, runID string, before marshal.Run, task marshal.Task) error {
	wait := task.PendingReviewWait(MarshalReviewAttempt(task))
	asked := task.LimitAsk != nil && task.LimitAsk.Stage == "review"
	if wait == nil && !asked {
		return nil
	}
	current, revision, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	i := taskIndex(current, task.PlanTaskID)
	if i < 0 || current.PlanID != before.PlanID || current.PlanVersion != before.PlanVersion ||
		current.ApprovalScopeDigest != before.ApprovalScopeDigest || current.CommandFence != before.CommandFence ||
		current.State == marshal.Closed {
		return model.ErrConflict
	}
	// The verdict can change the task state and advance its attempt.
	saved := current.Tasks[i].ReviewWait
	cleared := wait != nil && saved != nil && *saved == *wait
	if cleared {
		current.Tasks[i].ReviewWait = nil
	}
	if ask := current.Tasks[i].LimitAsk; asked && ask != nil && ask.ID == task.LimitAsk.ID {
		current.Tasks[i].LimitAsk, cleared = nil, true
	}
	if !cleared {
		return nil
	}
	return s.save(ctx, runID, current, revision)
}

// recordRequestedReviewWait runs with the run writer held. A superseded
// request leaves a notice on its task without offering actions for the old hand-in.
func (s *MarshalService) recordRequestedReviewWait(ctx context.Context, runID, taskID, digest string, wait marshal.ReviewWait) (marshal.ReviewWait, error) {
	current, revision, err := s.load(ctx, runID)
	if err != nil {
		return wait, err
	}
	i := taskIndex(current, taskID)
	if i < 0 {
		return wait, model.ErrNotFound
	}
	task := &current.Tasks[i]
	if digest == "" || TaskCommandDigest(*task) != digest {
		wait = marshal.ReviewWait{Superseded: true, Reason: "the requested hand-in was superseded"}
	} else {
		wait.Commit, wait.Attempt = task.ResultCommit, MarshalReviewAttempt(*task)
	}
	if old := task.ReviewWait; old != nil && *old == wait {
		return wait, nil
	}
	task.ReviewWait = &wait
	return wait, s.save(ctx, runID, current, revision)
}

// reviewedMeanwhile reports whether the hand-in an order asked to review, bound
// by digest, was accepted by another review while the order waited. Only the
// task's state changed then: the order is answered with that review.
func (s *MarshalService) reviewedMeanwhile(ctx context.Context, runID string, task marshal.Task, digest string, order OwnerSequenceTask) bool {
	if !marshal.ManualSafeguardsOptional || digest == "" || task.PlanCheckRecheck || task.State != marshal.Accepted || TaskCommandDigest(task.HandInSnapshot()) != digest {
		return false
	}
	row, err := s.Store.GetMarshalReview(ctx, runID, task.PlanTaskID, MarshalReviewAttempt(task))
	return err == nil && s.isPrimaryReview(row.Value) && order.acceptsReviewer(row.Value)
}
