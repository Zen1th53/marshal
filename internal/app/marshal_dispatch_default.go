//go:build governed

package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func activeDispatchTaskIDs(run marshal.Run, candidate marshal.Task, launched []MarshalDispatch) []string {
	seen := map[string]bool{candidate.PlanTaskID: true}
	var ids []string
	for _, other := range run.Tasks {
		if holdsWorkerSlot(other, candidate) && !seen[other.PlanTaskID] {
			seen[other.PlanTaskID] = true
			ids = append(ids, other.PlanTaskID)
		}
	}
	for _, d := range launched {
		if !seen[d.TaskID] {
			seen[d.TaskID] = true
			ids = append(ids, d.TaskID)
		}
	}
	return ids
}

// EvaluateDispatchAdmission evaluates whether candidate task t can launch
// concurrently in the governed edition, where Process 05 governed
// tasks always dispatch serially.
func EvaluateDispatchAdmission(run marshal.Run, t marshal.Task, taskIdx int, launched ...MarshalDispatch) DispatchAdmission {
	taskID := safeAdmissionTaskID(t.PlanTaskID)
	if adm, blocked := unmergedDependencyAdmission(run, t); blocked {
		return adm
	}
	if taskIdx < 0 {
		taskIdx = taskIndex(run, t.PlanTaskID)
	}
	activeIDs := activeDispatchTaskIDs(run, t, launched)
	if run.Process05Bound && t.Mode == marshal.Governed {
		if len(activeIDs) > 0 {
			return DispatchAdmission{
				Allowed:         false,
				Code:            AdmissionSerialPlan,
				Reason:          "governed plan tasks dispatch one at a time",
				TaskID:          taskID,
				BlockingTaskIDs: safeAdmissionTaskIDs(activeIDs),
			}
		}
		if taskIdx >= 0 {
			if earlier := earlierUnmergedTasks(run, taskIdx); len(earlier) > 0 {
				return DispatchAdmission{
					Allowed:         false,
					Code:            AdmissionSerialPlan,
					Reason:          "earlier governed task must be merged before dispatch",
					TaskID:          taskID,
					BlockingTaskIDs: safeAdmissionTaskIDs(earlier),
				}
			}
		}
	}
	limits, globalCap := marshal.EffectiveWorkerLimits(run.Settings)
	if len(activeIDs) >= globalCap {
		return DispatchAdmission{Code: AdmissionCapacity, Reason: fmt.Sprintf("global worker cap of %d reached", globalCap), EffectiveCap: globalCap, TaskID: taskID, BlockingTaskIDs: safeAdmissionTaskIDs(activeIDs)}
	}
	provider := normalizeProvider(t.Worker)
	var sameProvider []string
	for _, id := range activeIDs {
		if i := taskIndex(run, id); i >= 0 && normalizeProvider(run.Tasks[i].Worker) == provider {
			sameProvider = append(sameProvider, id)
		}
	}
	if cap := workerProviderLimit(limits, provider); len(sameProvider) >= cap {
		return DispatchAdmission{Code: AdmissionCapacity, Reason: fmt.Sprintf("%s worker cap of %d reached", provider, cap), Provider: provider, EffectiveCap: cap, TaskID: taskID, BlockingTaskIDs: safeAdmissionTaskIDs(sameProvider)}
	}
	return DispatchAdmission{Allowed: true, TaskID: taskID}
}

func canLaunchCandidate(run marshal.Run, t marshal.Task, launched []MarshalDispatch) (bool, bool) {
	adm := EvaluateDispatchAdmission(run, t, taskIndex(run, t.PlanTaskID), launched...)
	if !adm.Allowed {
		return false, adm.Code == AdmissionSerialPlan
	}
	return true, false
}

func shouldStopAfterLaunch(run marshal.Run, t marshal.Task) bool {
	return run.Process05Bound && t.Mode == marshal.Governed
}

func checkDispatchAdmission(run marshal.Run, t marshal.Task, taskIdx int) error {
	adm := EvaluateDispatchAdmission(run, t, taskIdx)
	if !adm.Allowed {
		return &DispatchAdmissionError{Admission: adm}
	}
	return nil
}

// reviewCollectedDispatch reviews a collected hand-in. CollectHandIn can also
// return a task without handing it in (a partial hand-in kept for retry);
// such a task has nothing to review yet.
func (s *MarshalService) reviewCollectedDispatch(ctx context.Context, runID, taskID string, observe MarshalObserver) error {
	run, _, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return errors.New("collected task is missing")
	}
	if run.Tasks[i].State != marshal.HandedIn || run.State == marshal.AwaitingUser || run.CommandFence != "" {
		return nil
	}
	return s.reviewAutomatically(ctx, runID, taskID, zeroMarshalCharge(), observe)
}

func serialProcess05Base(run marshal.Run) bool { return run.Process05Bound }

func pauseReturnedProcess05Task(_ *marshal.Run, _ marshal.Task) {}

// reworkLimitEscalationPause stops a task returned again after its
// reassignment; the person resolves the escalation.
func reworkLimitEscalationPause(t marshal.Task) marshal.Pause {
	return marshal.Pause{Reason: "Governed task " + t.PlanTaskID + " reached its rework limit.",
		Resolutions: []string{"resolve the escalation or amend the plan", reworkDropResolution(t.PlanTaskID)},
		Code:        marshal.CodeReworkLimit, Action: marshal.PauseResume, TaskID: t.PlanTaskID}
}

func reworkInTaskLane(_ marshal.Run, _ marshal.Task) bool { return false }

func prepareReturnedTaskRetry(_ marshal.Run, _ *marshal.Task) {}

func reworkFailedLaneWorker(_ marshal.Run, _ marshal.Task) bool { return false }

const marshalCheckEnvironment = "in a clean sandbox with no worker environment, network or temporary files from the worker. The source is read-only."

const isExtremeBuild = false

// retireWorkerReturns gives a worker a fresh return count on reassignment or
// retry.
func retireWorkerReturns(t *marshal.Task, worker string) { t.ReturnsByAgent[worker] = 0 }

// taskReturns counts every return a task has had in this run.
func taskReturns(t marshal.Task) int {
	n := t.DependencyReturns
	for _, returns := range t.ReturnsByAgent {
		n += returns
	}
	return n
}

// governedProviderSwitchAllowed reports whether the operator may switch a
// governed Process 05 task to another provider within its plan version.
const governedProviderSwitchAllowed = false

// mergeInPlanOrder keeps governed runs merging in plan order.
func mergeInPlanOrder(marshal.Run) bool { return true }
