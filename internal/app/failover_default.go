//go:build governed

package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// handleWorkerLimit escalates the task in default build when a provider limit occurs.
func (s *MarshalService) handleWorkerLimit(ctx context.Context, runID string, dispatch MarshalDispatch, handin marshal.HandIn, reason string, cooldown time.Duration) (marshal.HandIn, error) {
	reason = redactWorkerDiagnostic(reason)
	run, rev, loadErr := s.load(context.WithoutCancel(ctx), runID)
	if loadErr != nil {
		return handin, loadErr
	}
	i := taskIndex(run, dispatch.TaskID)
	if i < 0 {
		return handin, model.ErrNotFound
	}
	t := &run.Tasks[i]
	if err := marshal.SetTaskState(t, marshal.Escalated); err != nil {
		return marshal.HandIn{}, err
	}
	t.EscalationReason = "provider limit: " + reason
	t.EscalationCode = escalationCode(marshal.CodeProviderLimit, t.EscalationReason)
	run.Operation = nil
	pauseMarshal(&run, marshal.Pause{Reason: "provider limit: " + reason, Resolutions: []string{"resolve the provider limit before retrying"}, Code: marshal.CodeProviderLimit, Action: marshal.PauseResume})
	if saveErr := s.save(context.WithoutCancel(ctx), runID, run, rev); saveErr != nil {
		return handin, saveErr
	}
	alertErr := s.record(context.WithoutCancel(ctx), runID, dispatch.TaskID, events.EventTypeMarshalEscalated, map[string]any{
		"reason":   reason,
		"provider": t.Worker,
		"cooldown": cooldown.String(),
	})
	return handin, errors.Join(fmt.Errorf("provider limit: %s", reason), alertErr)
}

// GetEffectiveFailoverOrder returns enabled default providers in governed build.
func GetEffectiveFailoverOrder(s marshal.Settings) []string {
	var out []string
	for _, p := range MarshalProviders() {
		if s.ProviderEnabled(p) {
			out = append(out, p)
		}
	}
	return out
}

func orderReassignCandidates(_ marshal.Settings, names []string) []string { return names }

func isProviderFailover(t marshal.Task) bool                    { return false }
func providerFailoverBrief(t marshal.Task, brief string) string { return brief }

func finishProviderFailoverDispatch(t *marshal.Task) {}

func (s *MarshalService) prepareProviderDispatch(ctx context.Context, _ string, run *marshal.Run, index int, _ string) (providerDispatch, error) {
	policy := s.projectSettingsSnapshot(ctx, run.Settings)
	t := run.Tasks[index]
	if !policy.ProviderEnabled(t.Worker) {
		return providerDispatch{}, &ProviderDisabledError{Provider: t.Worker}
	}
	admission := providerDispatch{choice: s.dispatchWorkerChoice(ctx, policy, t)}
	if admission.choice != nil {
		admission.model = admission.choice.ModelArg
	}
	if providerHealthKey(t.Worker) == "agy" && admission.model == "" && s.Store != nil {
		if plan, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion); err == nil {
			if route := plan.Routes[t.PlanTaskID]; providerHealthKey(route.Provider) == "agy" {
				admission.model = route.Model
			}
		}
	}
	if s.runtime != nil && t.ImportedResult == nil {
		id, spent, err := s.builderSelector(ctx, *run, policy)(t, admission)
		if err != nil {
			return providerDispatch{}, err
		}
		admission.model, admission.spent = id, spent
		return s.admitWorkerModel(marshalRunID(*run), *run, t, admission)
	}
	admission, ok := s.runtime.agyWorkerDispatch(t, admission, nil, s.clock())
	if !ok {
		return admission, errAgyGroupLimit
	}
	return s.admitWorkerModel(marshalRunID(*run), *run, t, admission)
}

// admitWorkerModel lets Auto run a task on another model than the one without
// limit and says so. In Manual that is the owner's answer.
func (s *MarshalService) admitWorkerModel(runID string, run marshal.Run, t marshal.Task, admission providerDispatch) (providerDispatch, error) {
	if admission.spent == "" {
		return admission, nil
	}
	ask := marshal.LimitAsk{Stage: "build", From: t.Worker, FromModel: admission.spent, To: t.Worker, ToModel: admission.model}
	if !manualLimitAsk(run) {
		s.noteModelMoved(runID, t.Worker, admission.spent, admission.model, ask.Step(t.PlanTaskID))
		return admission, nil
	}
	if answer := limitMoveAnswered(t.LimitAsk, true); answer != nil && answer.SameProvider() && answer.ToModel == admission.model {
		return admission, nil
	}
	ask.ResetAt = s.limitReset(t.Worker, admission.spent, s.clock())
	return providerDispatch{}, &LimitAskError{Ask: ask, Task: t.PlanTaskID}
}

func providerFailoverPending(marshal.Task) bool { return false }

// hostLaneCapAdmission holds a start back while the host has lowered the
// number of workers Marshal starts (the thermal guard, in memory only). It
// reads the hook only and never touches a running worker: a task waits
// until a worker hands in. It admits when the hook is unset or does not
// lower the configured global cap, and always in Manual.
func (s *MarshalService) hostLaneCapAdmission(run marshal.Run, t marshal.Task, launched []MarshalDispatch) DispatchAdmission {
	adm := DispatchAdmission{Allowed: true, TaskID: safeAdmissionTaskID(t.PlanTaskID)}
	_, globalCap := marshal.EffectiveWorkerLimits(run.Settings)
	hostCap := s.hostLaneCap(run, globalCap)
	if hostCap >= globalCap {
		return adm
	}
	ids := activeDispatchTaskIDs(run, t, launched)
	if len(ids) < hostCap {
		return adm
	}
	return DispatchAdmission{Code: AdmissionCapacity, Reason: fmt.Sprintf("global worker cap of %d reached (%d slots held)", hostCap, len(ids)), EffectiveCap: hostCap, TaskID: adm.TaskID, BlockingTaskIDs: safeAdmissionTaskIDs(ids)}
}

// recoveryAdmission admits every launch the batch dispatcher allows, within
// the host's lowered worker cap: this edition keeps its quota pause and does
// not pace a recovery.
func (s *MarshalService) recoveryAdmission(_ context.Context, run marshal.Run, t marshal.Task, launched []MarshalDispatch, _ time.Time) (DispatchAdmission, []string, int) {
	return s.hostLaneCapAdmission(run, t, launched), nil, 0
}

func (s *MarshalService) takeRecoveryStarts([]string, time.Time, int) func() { return func() {} }

func (s *MarshalService) reserveRecoveryStart(_ context.Context, _ string, run marshal.Run, t marshal.Task, _ string) (func(), error) {
	if adm := s.hostLaneCapAdmission(run, t, nil); !adm.Allowed {
		return nil, &DispatchAdmissionError{Admission: adm}
	}
	return func() {}, nil
}

// moveLimitedManualWorkers keeps the governed edition's plan as approved.
func (r *Runtime) moveLimitedManualWorkers(*MarshalDraft, func(string) bool) ([]string, error) {
	return nil, nil
}
