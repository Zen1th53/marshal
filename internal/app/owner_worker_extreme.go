//go:build !governed

package app

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// workerCannotRun says why worker cannot run a task on model now ("" when
// it can): turned off by the owner, not installed, not signed in, or out of
// limit. Out of limit means the model group the task would use is spent
// (ModelQuotaLeft) or, when that model is unknown, the group Marshal would
// use on the provider (QuotaLeft); a spent group the task does not use never
// counts. It only reads: nothing is marked as cooling.
func (s *MarshalService) workerCannotRun(ctx context.Context, worker, model string, policy marshal.Settings, now time.Time) string {
	if !policy.ProviderEnabled(worker) {
		return "is turned off in project settings"
	}
	if s.InstalledVersion != nil && s.InstalledVersion(ctx, worker) == "" {
		return "is not installed"
	}
	if s.runtime != nil && s.runtime.ProviderCheckSnapshot(worker).Auth.Status == AuthStatusNotSignedIn {
		return "is not signed in (" + workerSigninInstruction(worker) + ")"
	}
	placed := false
	if model != "" && s.ModelQuotaLeft != nil {
		left, known, scoped := s.ModelQuotaLeft(worker, model)
		if known && left <= 0 {
			return "has no limit left for " + model
		}
		placed = known || scoped
	}
	if model != "" && modelLimited(worker, model, now) {
		return "reached its limit for " + model + " (usable again at " + formatLocalUntil(modelOutUntil(worker, model), now) + ")"
	}
	if !placed && s.QuotaLeft != nil {
		if left, known := s.QuotaLeft(worker); known && left <= 0 {
			return "has no limit left"
		}
	}
	if until, cooling := getProviderCooldownUntil(worker); cooling && now.Before(until) {
		return "reached its limit (usable again at " + formatLocalUntil(until, now) + ")"
	}
	return ""
}

// ownerWorkerRefusal is the refusal of a build whose worker the owner chose
// and which cannot run now; nil when it can. The run is not changed.
func (s *MarshalService) ownerWorkerRefusal(ctx context.Context, run marshal.Run, t marshal.Task, policy marshal.Settings, now time.Time) error {
	reason := s.workerCannotRun(ctx, t.Worker, usedModel(t.Worker, s.taskModel(ctx, run, t, now)), policy, now)
	if reason == "" {
		return nil
	}
	return s.ownerWorkerError(ctx, t, reason, policy, now)
}

// ownerWorkerError names the providers that can run t now beside reason.
func (s *MarshalService) ownerWorkerError(ctx context.Context, t marshal.Task, reason string, policy marshal.Settings, now time.Time) *OwnerWorkerError {
	drivers := s.Drivers
	if t.Mode == marshal.Governed && s.GovernedDrivers != nil {
		drivers = s.GovernedDrivers
	}
	refusal := &OwnerWorkerError{Task: t.PlanTaskID, Provider: t.Worker, Reason: reason}
	for _, want := range GetEffectiveFailoverOrder(policy) {
		if marshalHarnessName(want) == marshalHarnessName(t.Worker) {
			continue
		}
		name, d := driverNamed(drivers, want)
		if d == nil || d.Mode() != t.Mode {
			continue
		}
		if s.workerCannotRun(ctx, name, usedModel(name, s.candidateModel(ctx, name, now)), policy, now) == "" {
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
