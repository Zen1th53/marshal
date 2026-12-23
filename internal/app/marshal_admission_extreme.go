//go:build !governed

package app

import (
	"context"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Gradual admission after a limit reset. When a provider's cooldown ends,
// every task that waited on it is ready at once; launching them all in one
// burst can hit the limit again at once. While a provider (or the one model
// of it a task runs on) recovers, admission allows one start immediately,
// then at most one new start per recoveryInterval until the provider's
// normal cap, counting every lane already in use. A recovery opens only from
// a cooldown that ended; when the limits reader is wired and cannot read the
// limit after the reset, the task is held instead.

// recoveryFamilies are the provider health keys whose recovery paces t: its
// provider and, when known, the model it runs on.
func recoveryFamilies(t marshal.Task, taskModel string) []string {
	keys := []string{providerHealthKey(t.Worker)}
	if taskModel != "" {
		keys = append(keys, providerHealthKey(modelHealthKey(t.Worker, taskModel)))
	}
	return keys
}

// heldLanes counts the lanes in use for candidate t: tasks running, tasks
// whose exit is not proved, approvals that keep a live worker, and launches
// of this round not yet visible in run.
func heldLanes(run marshal.Run, t marshal.Task, launched []MarshalDispatch) (int, []string) {
	var ids []string
	for _, other := range run.Tasks {
		if holdsWorkerSlot(other, t) {
			ids = append(ids, other.PlanTaskID)
		}
	}
	for _, d := range launched {
		if i := taskIndex(run, d.TaskID); (i < 0 || !holdsWorkerSlot(run.Tasks[i], t)) && d.TaskID != t.PlanTaskID {
			ids = append(ids, d.TaskID)
		}
	}
	return len(ids), ids
}

// recoveryAdmission is the last admission check before t launches at now:
// the lane cap new admissions use (with a temporary host lane cap), the
// recovery pace of its provider and model, and a readable limit after a
// reset. It reads only; the caller takes the start with takeRecoveryStarts.
// It returns the families to take and their cap.
func (s *MarshalService) recoveryAdmission(ctx context.Context, run marshal.Run, t marshal.Task, launched []MarshalDispatch, now time.Time) (DispatchAdmission, []string, int) {
	taskModel := usedModel(t.Worker, s.taskModel(ctx, run, t, now))
	return s.recoveryAdmissionForRetry(run, t, launched, now, taskModel, false)
}

func (s *MarshalService) recoveryAdmissionForRetry(run marshal.Run, t marshal.Task, launched []MarshalDispatch, now time.Time, taskModel string, retry bool) (DispatchAdmission, []string, int) {
	adm := DispatchAdmission{Allowed: true, TaskID: safeAdmissionTaskID(t.PlanTaskID), Provider: providerHealthKey(t.Worker)}
	limits, laneCap := marshal.EffectiveWorkerLimits(run.Settings)
	laneCap = s.hostLaneCap(run, laneCap)
	adm.EffectiveCap = laneCap
	held, ids := heldLanes(run, t, launched)
	if held >= laneCap {
		adm.Allowed = false
		adm.Code = AdmissionCapacity
		adm.Provider = ""
		adm.Reason = fmt.Sprintf("global worker cap of %d reached (%d slots held)", laneCap, held)
		adm.BlockingTaskIDs = safeAdmissionTaskIDs(ids)
		return adm, nil, 0
	}
	rampCap := min(workerProviderLimit(limits, normalizeProvider(t.Worker)), laneCap)
	keys := recoveryFamilies(t, taskModel)
	for i, key := range keys {
		if !providerHealth.Recovering(key, now, rampCap) {
			continue
		}
		if !retry && !s.limitKnown(t.Worker, taskModel, i > 0) {
			adm.Allowed = false
			adm.Code = AdmissionQuotaUnknown
			adm.Reason = fmt.Sprintf("%s's usage limit cannot be read after its reset; refresh its usage or approve a plan change", adm.Provider)
			return adm, nil, 0
		}
		if retry, ok := providerHealth.RampAdmit(key, now, rampCap); !ok {
			adm.Allowed = false
			adm.Code = AdmissionRecoveryRamp
			adm.Reason = fmt.Sprintf("%s is back from its usage limit: new tasks start one every %s", adm.Provider, recoveryInterval)
			adm.RetryAt = &retry
			return adm, nil, 0
		}
	}
	return adm, keys, rampCap
}

// limitKnown reports whether the limits reader can read worker's limit
// (its model's when model is set). Without a reader, the cooldown's end is
// the only sample there is.
func (s *MarshalService) limitKnown(worker, taskModel string, forModel bool) bool {
	if forModel && s.ModelQuotaLeft != nil {
		_, known, _ := s.ModelQuotaLeft(worker, taskModel)
		return known
	}
	if s.QuotaLeft == nil {
		return true
	}
	_, known := s.QuotaLeft(worker)
	return known
}

// takeRecoveryStarts records a start at now on every recovering family and
// returns the undo for a start that did not begin.
func (s *MarshalService) takeRecoveryStarts(keys []string, now time.Time, rampCap int) func() {
	undos := make([]func(), 0, len(keys))
	for _, key := range keys {
		undos = append(undos, providerHealth.RampTake(key, now, rampCap))
	}
	return func() {
		for _, undo := range undos {
			undo()
		}
	}
}

// reserveRecoveryStart checks the final provider and atomically takes all
// recovering families, so other projects cannot admit the same interval.
func (s *MarshalService) reserveRecoveryStart(ctx context.Context, runID string, run marshal.Run, t marshal.Task, taskModel string) (func(), error) {
	now := s.clock()
	answer, ok := ctx.Value(retryLimitKey{}).(*retryLimit)
	allowUnknown := ok && manualLimitAsk(run) && answer.run == runID && answer.task == t.PlanTaskID && answer.provider == providerHealthKey(t.Worker) && answer.used.CompareAndSwap(false, true)
	adm, keys, cap := s.recoveryAdmissionForRetry(run, t, nil, now, taskModel, allowUnknown)
	if !adm.Allowed {
		return nil, &DispatchAdmissionError{Admission: adm}
	}
	undo, retry, ok := providerHealth.RampReserve(keys, now, cap)
	if !ok {
		adm.Allowed = false
		adm.Code = AdmissionRecoveryRamp
		adm.Reason = fmt.Sprintf("%s is back from its usage limit: new tasks start one every %s", adm.Provider, recoveryInterval)
		adm.RetryAt = &retry
		return nil, &DispatchAdmissionError{Admission: adm}
	}
	return undo, nil
}
