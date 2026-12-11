package app

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// OwnerWorkerError is a build refused because the provider the owner gave
// the task with a reassignment cannot run it now. MARSHAL never replaces
// that choice on its own: the task keeps its worker, and the refusal says
// why the provider cannot run and which providers can.
type OwnerWorkerError struct {
	Task     string
	Provider string
	// Reason completes "<provider> ...": "is not installed", "is not signed
	// in", "has no limit left for <model>".
	Reason string
	// Choices are the providers that can run the task now, best first.
	Choices []string
	// Fixed names the state of a task /marshal reassign does not apply to
	// (a hand-in kept for a rebuild, a task returned for rework); "" when
	// the owner can reassign the task as it is. The refusal then never
	// offers that command.
	Fixed marshal.TaskState
}

// Error starts with "task <id>", so the Manual stage shows it as written.
func (e *OwnerWorkerError) Error() string {
	reason, next := e.StopReason()
	return fmt.Sprintf("task %s was not started: %s %s", e.Task, reason, next)
}

// StopReason implements the Board's stop reason.
func (e *OwnerWorkerError) StopReason() (string, string) {
	provider := providerHealthKey(e.Provider)
	reason := fmt.Sprintf("You gave task %s to %s, and %s %s. MARSHAL did not move it.", e.Task, provider, provider, strings.TrimSuffix(e.Reason, "."))
	if e.Fixed != "" {
		// The command would be refused for this task: only what works is
		// offered.
		next := "Fix that, then build again."
		if e.Fixed == marshal.HandedIn {
			next = fmt.Sprintf("Fix that, then build again, or keep the work it already handed in: /marshal merge %s.", e.Task)
		}
		if len(e.Choices) > 0 {
			next += fmt.Sprintf(" (%s can run now, but a task that is %s cannot be given to another provider.)", strings.Join(e.Choices, " and "), plainTaskState(e.Fixed))
		}
		return reason, next
	}
	if len(e.Choices) == 0 {
		return reason, "No other provider can run it now. Fix that, then build again."
	}
	next := fmt.Sprintf("Fix that and build again, or choose another: /marshal reassign %s %s", e.Task, e.Choices[0])
	if len(e.Choices) > 1 {
		next += " (also usable: " + strings.Join(e.Choices[1:], ", ") + ")"
	}
	return reason, next + "."
}

// plainTaskState is a task state in the owner's words.
func plainTaskState(state marshal.TaskState) string {
	switch state {
	case marshal.HandedIn:
		return "handed in"
	case marshal.Returned:
		return "returned for rework"
	}
	return strings.ReplaceAll(string(state), "_", " ")
}

// ownerChoseWorker reports a task whose current worker is the provider the
// owner gave it with a reassignment.
func ownerChoseWorker(t marshal.Task) bool {
	return t.HasOwnerWorker()
}

// ownerCanReassign reports whether /marshal reassign applies to t as it is:
// the states reassign() accepts from the operator. Every text that offers
// the command asks this first, so it never offers a command that would be
// refused.
func ownerCanReassign(t marshal.Task) bool {
	switch t.State {
	case marshal.Escalated:
		return !isPermanentEscalation(t)
	case marshal.Reassigned:
		return true
	case marshal.Queued:
		return t.Mode == marshal.Native || governedProviderSwitchAllowed
	}
	return false
}

// CanReassignTask exposes the writer's task-state eligibility to the Web Board.
func CanReassignTask(t marshal.Task) bool { return ownerCanReassign(t) }

// keepOwnerWorkers carries the owner's choice of worker over a plan
// amendment or a task list saved again. tasks replaced previous; a task of
// the same ID that is not finished keeps the worker the owner gave it and
// the record of that choice, whatever worker the new definition names: the
// definition comes from the model, which does not know of the reassignment,
// and an amendment of another task must not unpin this one. A finished task
// and a task the amendment already kept whole are left alone.
func keepOwnerWorkers(previous, tasks []marshal.Task) {
	for i := range tasks {
		if tasks[i].OwnerWorker != "" {
			continue
		}
		for _, old := range previous {
			if old.PlanTaskID != tasks[i].PlanTaskID {
				continue
			}
			if ownerChoseWorker(old) && old.State != marshal.Merged && old.State != marshal.Cancelled && tasks[i].State != marshal.Merged && tasks[i].State != marshal.Cancelled {
				tasks[i].Worker, tasks[i].OwnerWorker = old.Worker, old.OwnerWorker
				tasks[i].WorkerChoice = old.WorkerChoiceFor(old.Worker)
			}
			break
		}
	}
}

// recordedOwnerWorkers reads the owner's choice of worker from a run's
// decisions: for each task, the worker of its latest reassignment when the
// operator made that reassignment. A later reassignment by the runtime
// supersedes it (the task is then absent).
func recordedOwnerWorkers(decisions []events.Event) map[string]string {
	seen := map[string]bool{}
	out := map[string]string{}
	for i := len(decisions) - 1; i >= 0; i-- {
		e := decisions[i]
		if e.Type != events.EventTypeMarshalTaskReassigned || e.TaskID == "" || seen[e.TaskID] {
			continue
		}
		seen[e.TaskID] = true
		worker, _ := e.Data["worker"].(string)
		if e.Data["actor"] == "operator" && e.Data["self_approved"] != true && worker != "" {
			out[e.TaskID] = worker
		}
	}
	return out
}

// restoreOwnerWorkers gives the tasks of a run saved before OwnerWorker
// existed the owner's recorded choice: an unfinished task with no recorded
// choice whose worker is still the one the operator's latest reassignment
// named. It reports whether a task changed. A run whose every reassigned
// task already carries its choice is left as it is.
func restoreOwnerWorkers(run *marshal.Run, recorded map[string]string) bool {
	changed := false
	for i := range run.Tasks {
		t := &run.Tasks[i]
		worker, ok := recorded[t.PlanTaskID]
		if !ok || t.OwnerWorker != "" || t.Worker == "" || t.State == marshal.Merged || t.State == marshal.Cancelled {
			continue
		}
		if marshalHarnessName(worker) == marshalHarnessName(t.Worker) {
			t.OwnerWorker = t.Worker
			changed = true
		}
	}
	return changed
}

const ownerWorkerCacheLimit = 128

// ownerWorkerRecord keeps, per run, the owner's choices read from the run's
// decisions (recordedOwnerWorkers), so a run is not read again on every
// snapshot. It belongs to one Runtime (one store). An entry is forgotten
// whenever a reassignment is recorded for its run or the cache needs room.
type ownerWorkerRecord struct {
	mu   sync.Mutex
	runs map[string]map[string]string
}

func (c *ownerWorkerRecord) get(runID string) (map[string]string, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	recorded, ok := c.runs[runID]
	return recorded, ok
}

func (c *ownerWorkerRecord) set(runID string, recorded map[string]string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.runs == nil {
		c.runs = map[string]map[string]string{}
	}
	if _, exists := c.runs[runID]; !exists && len(c.runs) >= ownerWorkerCacheLimit {
		for cachedRun := range c.runs {
			delete(c.runs, cachedRun)
			break
		}
	}
	c.runs[runID] = recorded
}

func (c *ownerWorkerRecord) forget(runID string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.runs, runID)
}

// ownerWorkersOf is restoreOwnerWorkers for a run as it is read. A run
// saved before OwnerWorker existed loads with none, although the owner's
// reassignment is in its decisions: without this, MARSHAL would silently
// replace a choice the owner made before upgrading. The decisions are read
// only for a run with an unfinished task that carries no choice, and once
// per run while no reassignment is recorded (ownerWorkerRecord); the choice
// is stored with the run's next save. A failed read restores nothing and
// the next read tries again.
func (s *MarshalService) ownerWorkersOf(ctx context.Context, runID string, run *marshal.Run) {
	if s == nil || s.Store == nil || run.State == marshal.Closed {
		return
	}
	candidate := false
	for _, t := range run.Tasks {
		if t.OwnerWorker == "" && t.Worker != "" && t.State != marshal.Merged && t.State != marshal.Cancelled {
			candidate = true
			break
		}
	}
	if !candidate {
		return
	}
	recorded, ok := s.ownerWorkers.get(runID)
	if !ok {
		decisions, err := s.Store.MarshalDecisions(ctx, runID)
		if err != nil {
			return
		}
		recorded = recordedOwnerWorkers(decisions)
		s.ownerWorkers.set(runID, recorded)
	}
	restoreOwnerWorkers(run, recorded)
}

// reassignmentRecorded forgets what was read of a run's reassignments when
// a new one is recorded.
func (s *MarshalService) reassignmentRecorded(runID string, kind events.EventType) {
	if s != nil && kind == events.EventTypeMarshalTaskReassigned {
		s.ownerWorkers.forget(runID)
	}
}

// unassignableDraftWorkers refuses a task list that still has a task on a
// provider that is spent or that the owner turned off: no other provider
// could take it. out says whether a task's provider cannot take it, why
// what is wrong with that provider for the task.
func unassignableDraftWorkers(draft MarshalDraft, out func(marshal.Task) bool, why func(marshal.Task) string) error {
	for _, task := range draft.Tasks {
		provider := reassignProviderName(task.Worker)
		if provider == "" || task.HasOwnerWorker() || !out(task) {
			continue
		}
		return fmt.Errorf("task %s cannot be given to %s: %s, and no other installed provider is turned on with limit left. Wait for a limit to reset or turn a provider on in Settings, then save the tasks again", task.PlanTaskID, provider, why(task))
	}
	return nil
}
