//go:build !governed

package app

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// workerCannotRun says why worker cannot run a task on model now ("" when
// it can): turned off by the owner, not installed, not signed in, or out of
// limit. Not signed in is what the provider check found or what the Board
// shows from the provider's own limits report (SignedOut), so a build never
// starts on a provider the Board calls signed out. Out of limit means the
// model group the task would use is spent (ModelQuotaLeft) or, when that
// model is unknown, the group Marshal would use on the provider
// (QuotaLeft); a spent group the task does not use never counts, and a
// provider-wide cooldown does not either when that group was read with
// limit left after it (providerCoolingFor). For an exhausted Codex
// account it may first ask the owner whether to switch or wait.
func (s *MarshalService) workerCannotRun(ctx context.Context, worker, model string, policy marshal.Settings, now time.Time) string {
	if reason := s.workerCannotStart(ctx, worker, model, policy, now); reason != "" {
		return reason
	}
	return s.workerLimitReason(worker, model, now)
}

// workerCannotStart is workerCannotRun before any limit is read: switched
// off, not installed or not signed in.
func (s *MarshalService) workerCannotStart(ctx context.Context, worker, model string, policy marshal.Settings, now time.Time) string {
	if !policy.ProviderEnabled(worker) {
		return "is turned off in project settings"
	}
	if s.InstalledVersion != nil && s.InstalledVersion(ctx, worker) == "" {
		return "is not installed"
	}
	s.runtime.switchCodexHomeForDispatch(worker, model, now)
	signedOut := s.SignedOut != nil && s.SignedOut(worker)
	if !signedOut && s.runtime != nil {
		signedOut = s.runtime.ProviderCheckSnapshot(worker).Auth.Status == AuthStatusNotSignedIn
	}
	if signedOut {
		return "is not signed in (" + workerSigninInstruction(worker) + ")"
	}
	return ""
}

// workerLimitReason is the limit part of workerCannotRun: why worker is out
// of limit for a task that runs on model now ("" when it has limit left). It
// is the one predicate dispatch admission and the first-use provider check
// both ask, so a check never calls a provider the admission would refuse.
func (s *MarshalService) workerLimitReason(worker, model string, now time.Time) string {
	s.runtime.switchCodexHomeForDispatch(worker, model, now)
	placed := false
	if model != "" && s.ModelQuotaLeft != nil {
		left, known, scoped := s.ModelQuotaLeft(worker, model)
		if known && left <= 0 {
			return "has no limit left for " + model
		}
		placed = known || scoped
	}
	if providerHealthKey(worker) == "agy" && !agyModelAvailable(s.runtime.agyQuota(now), model, now) {
		return "has no quota left for " + model
	}
	if model != "" && modelLimited(worker, model, now) {
		return "reached its limit for " + model + " (usable again at " + formatLocalUntil(modelOutUntil(worker, model), now) + ")"
	}
	if !placed && s.QuotaLeft != nil {
		if left, known := s.QuotaLeft(worker); known && left <= 0 {
			return "has no limit left"
		}
	}
	if s.providerCoolingFor(worker, model, now) {
		until, _ := getProviderCooldownUntil(worker)
		return "reached its limit (usable again at " + formatLocalUntil(until, now) + ")"
	}
	return ""
}

// ownerWorkerRefusal is the refusal of a build whose worker the owner chose
// and which cannot run now; nil when it can. The run is not changed. The
// model judged is the one the launch then names.
func (s *MarshalService) ownerWorkerRefusal(ctx context.Context, t marshal.Task, model string, modelErr error, policy marshal.Settings, now time.Time) error {
	reason := s.workerCannotStart(ctx, t.Worker, model, policy, now)
	if reason == "" {
		reason = s.workerLimitReason(t.Worker, model, now)
		if reason != "" && modelErr != nil {
			// No model could be chosen, so a limit read without one names
			// the wrong cause: say why no model could be chosen.
			detail := reviewErrorText(modelErr)
			var noModel *roleModelError
			if errors.As(modelErr, &noModel) {
				detail = noModel.detail
			}
			reason = "has no model it can run now (" + detail + ")"
		}
	}
	if reason == "" {
		return nil
	}
	fixed := marshal.TaskState("")
	if !ownerCanReassign(t) {
		fixed = t.State
	}
	return s.ownerWorkerError(ctx, t, reason, fixed, policy, now)
}

// ownerWorkerError names the providers that can run t now beside reason.
// fixed is the state that keeps /marshal reassign from applying to t, ""
// when it applies.
func (s *MarshalService) ownerWorkerError(ctx context.Context, t marshal.Task, reason string, fixed marshal.TaskState, policy marshal.Settings, now time.Time) *OwnerWorkerError {
	drivers := s.Drivers
	if t.Mode == marshal.Governed && s.GovernedDrivers != nil {
		drivers = s.GovernedDrivers
	}
	refusal := &OwnerWorkerError{Task: t.PlanTaskID, Provider: t.Worker, Reason: reason, Fixed: fixed}
	for _, want := range GetEffectiveFailoverOrder(policy) {
		if marshalHarnessName(want) == marshalHarnessName(t.Worker) {
			continue
		}
		name, d := driverNamed(drivers, want)
		if d == nil || d.Mode() != t.Mode {
			continue
		}
		if s.workerCannotRun(ctx, name, usedModel(name, s.dispatchModel(ctx, marshal.Run{}, marshal.Task{Worker: name, Mode: t.Mode}, policy, now).model), policy, now) == "" {
			refusal.Choices = append(refusal.Choices, name)
		}
	}
	return refusal
}

// driverNamed is the driver of provider want under the name the run's
// drivers use for it ("claude" or "claude-code").
func driverNamed(drivers map[string]driver.Driver, want string) (string, driver.Driver) {
	if d := drivers[want]; d != nil {
		return want, d
	}
	for name, d := range drivers {
		if d != nil && marshalHarnessName(name) == marshalHarnessName(want) {
			return name, d
		}
	}
	return "", nil
}
