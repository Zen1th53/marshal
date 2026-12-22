//go:build !governed

package execution

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func taskWorktreeID(run ExecutionRun, task TaskExecution) string {
	if run.ParentRunID == "" {
		return branchTaskID(task.TaskID)
	}
	return branchTaskID(run.RunID)
}

// Parent binding excludes mutable execution state and child pointers. Every
// lane retains the exact approved task definition, goal, plan, project and root.
func taskLaneBinding(run ExecutionRun, task TaskExecution, base string) string {
	data, _ := json.Marshal(struct {
		Root, Parent, Goal, Plan, Base string
		GoalRevision, PlanVersion      int64
		Task                           TaskExecution
	}{run.Provenance.RepoRoot, run.RunID, run.GoalID, run.PlanID, base, run.GoalRevision, run.PlanVersion, task})
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func laneScopeConflict(task, other TaskExecution) error {
	conflict := func(detail string) error {
		return fmt.Errorf("%w: task lane scope for %q: expected scope %q to be disjoint from active task %q, found scope %q (%s)",
			ErrLeaseConflict, task.TaskID, task.TargetFiles, other.TaskID, other.TargetFiles, detail)
	}
	for _, scoped := range []TaskExecution{task, other} {
		if len(scoped.TargetFiles) == 0 {
			return conflict(fmt.Sprintf("task %q has no bounded paths", scoped.TaskID))
		}
		for _, path := range scoped.TargetFiles {
			if path == "" || path == "." || filepath.IsAbs(path) || !filepath.IsLocal(path) || strings.ContainsAny(path, "*?[") {
				return conflict(fmt.Sprintf("path %q in task %q cannot be proven disjoint", path, scoped.TaskID))
			}
		}
	}
	for _, path := range task.TargetFiles {
		for _, activePath := range other.TargetFiles {
			if ResourcesOverlap([]string{path}, []string{activePath}) {
				return conflict(fmt.Sprintf("conflicting paths %q and %q", path, activePath))
			}
		}
	}
	return nil
}

// OpenTaskLane reserves one durable execution domain from the original parent.
// It never approves a task or starts a provider. Successful dependencies are
// copied only from canonical completed sibling lanes, retaining their evidence.
func (e *Engine) OpenTaskLane(ctx context.Context, parentID, taskID, base string) (*ExecutionRun, error) {
	return e.OpenTaskLaneRework(ctx, parentID, taskID, base, 0)
}

// taskLaneID is the deterministic lane identity of one task attempt. Rework 0
// keeps the original identity; each rework of a returned task gets its own.
func taskLaneID(parentID, taskID string, rework int) string {
	key := parentID + "\x00" + taskID
	if rework > 0 {
		key += fmt.Sprintf("\x00rework-%d", rework)
	}
	h := sha256.Sum256([]byte(key))
	return "lane-" + hex.EncodeToString(h[:16])
}

// TaskLaneID reports the lane identity of a task attempt under a parent run.
func TaskLaneID(parentID, taskID string, rework int) string {
	return taskLaneID(parentID, taskID, rework)
}

// TaskLaneAttempt reports the attempt number of lane for taskID under
// parentID, and whether lane is such an attempt at all.
func TaskLaneAttempt(parentID, taskID, lane string) (int, bool) {
	for n := 0; n <= maxTaskLaneAttempts; n++ {
		if lane == taskLaneID(parentID, taskID, n) {
			return n, true
		}
	}
	return 0, false
}

// OpenTaskLaneRework reserves the execution domain for one attempt of a task.
// Rework n > 0 is a returned task's next attempt inside the same approved
// parent: it opens a fresh lane from the same original task binding and base,
// only directly after attempt n-1, and only once that lane no longer runs.
// The previous lane and its evidence are retained; the parent points at the
// newest attempt, so a stale lane cannot reserve calls or transport again.
func (e *Engine) OpenTaskLaneRework(ctx context.Context, parentID, taskID, base string, rework int) (*ExecutionRun, error) {
	return e.openTaskLane(ctx, parentID, taskID, base, rework, false)
}

// OpenReplannedTaskLane opens a newly bound Marshal run's first attempt.
// The admitted base must descend from the approved parent base. The immediately
// preceding lane belongs to the earlier run and keeps its own base and work.
func (e *Engine) OpenReplannedTaskLane(ctx context.Context, parentID, taskID, base string, attempt int) (*ExecutionRun, error) {
	return e.openTaskLane(ctx, parentID, taskID, base, attempt, true)
}

func (e *Engine) openTaskLane(ctx context.Context, parentID, taskID, base string, rework int, replanned bool) (*ExecutionRun, error) {
	if rework < 0 || rework > maxTaskLaneAttempts {
		return nil, fmt.Errorf("%w: task lane attempt %d out of range (0..%d)", ErrRunInvalid, rework, maxTaskLaneAttempts)
	}
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	e.laneCommitMu.Lock()
	defer e.laneCommitMu.Unlock()
	parent, err := e.store.GetRun(ctx, parentID)
	if err != nil {
		return nil, err
	}
	// A rework may follow the last lane's completion: the parent summary is then
	// done pending verification and reopens for the returned task's attempt.
	reopen := rework > 0 && parent.State == RunDonePendingVerification
	switch {
	case parent.ParentRunID != "":
		return nil, fmt.Errorf("%w: task lane parent_run_id: expected a root, found child of %q", ErrRunInvalid, parent.ParentRunID)
	case parent.Mode != plan.ModeUltra:
		return nil, fmt.Errorf("%w: task lane parent mode: expected %q, found %q", ErrRunInvalid, plan.ModeUltra, parent.Mode)
	case parent.Delivery != DeliveryPreserveBranch:
		return nil, fmt.Errorf("%w: task lane parent delivery: expected %q, found %q", ErrRunInvalid, DeliveryPreserveBranch, parent.Delivery)
	case base == "":
		return nil, fmt.Errorf("%w: task lane base_commit: expected an admitted commit, found an empty value", ErrRunInvalid)
	case (parent.State.IsTerminal() && !reopen) || parent.State == RunPaused:
		return nil, fmt.Errorf("%w: task lane parent state: expected an open run, found %q", ErrRunInvalid, parent.State)
	}
	canonicalRoot, rootErr := filepath.EvalSymlinks(e.cfg.ProjectRoot)
	boundRoot, boundErr := filepath.EvalSymlinks(parent.Provenance.RepoRoot)
	if rootErr != nil || boundErr != nil || canonicalRoot != boundRoot {
		return nil, ErrIsolationCompromised
	}
	if err = e.ValidateRunGoal(ctx, parent); err != nil {
		return nil, err
	}
	task, ok := parent.Tasks[taskID]
	if parent.RetainedMerges[taskID] != "" {
		return nil, fmt.Errorf("%w: task %q already has a retained merge", ErrRunInvalid, taskID)
	}
	if err := validateTaskLaneOrigin(task, ok, parentID, taskID, base); err != nil {
		return nil, err
	}
	if _, active := e.activeRuns[parentID]; active {
		return nil, fmt.Errorf("%w: whole parent is already executing", ErrInvalidStateTransition)
	}
	binding := taskLaneBinding(parent, task, base)
	id := taskLaneID(parentID, taskID, rework)
	var orphan *ExecutionRun
	if existing, readErr := e.store.GetRun(ctx, id); readErr == nil {
		if existing.ParentRunID != parentID || existing.ParentBinding != binding || existing.LaneTaskID != taskID || existing.BaseCommit != base {
			return nil, taskLaneIdentityMismatch(existing, parentID, taskID, base, binding)
		}
		if _, live := e.activeRuns[id]; !live && (existing.State == RunRunning || existing.State == RunCancelling) {
			return nil, fmt.Errorf("%w: orphan task lane requires explicit reconciliation", ErrRunBlocked)
		}
		orphan = &existing
	} else if !errors.Is(readErr, ErrRunNotFound) {
		return nil, readErr
	}
	if current := parent.TaskLanes[taskID]; current != "" {
		lane, err := e.store.GetRun(ctx, current)
		if err != nil {
			return nil, err
		}
		// A provider switch supersedes the previous attempt's binding; that
		// attempt may precede the switched one but is never resumed. Its
		// binding (which hashes its base) retires with it, so the switched
		// attempt may start from a newer base: a reassigned task with
		// dependencies starts from the current integration head. Without a
		// switch every attempt keeps the original binding and base.
		baseRebound := current != id && slices.Contains(parent.TaskProviderSwitches[taskID].PriorBindings, lane.ParentBinding)
		// A returned task rebuilt on the integration head that its merged
		// siblings moved (AdvanceTaskLaneBase) opens from exactly that base.
		baseRebound = baseRebound || current != id && laneBaseAdvanced(parent, taskID, lane, base)
		if replanned && current != id {
			previous := taskLaneID(parentID, taskID, rework-1)
			if rework == 0 || current != previous {
				return nil, fmt.Errorf("%w: task lane predecessor: expected %q, found %q", ErrRunConflict, previous, current)
			}
			if lane.ParentRunID != parentID || lane.LaneTaskID != taskID || lane.ParentBinding != taskLaneBinding(parent, task, lane.BaseCommit) {
				return nil, taskLaneIdentityMismatch(lane, parentID, taskID, lane.BaseCommit, taskLaneBinding(parent, task, lane.BaseCommit))
			}
			if err := requiredCompletionAncestry(ctx, parent.Provenance.RepoRoot, parent.BaseCommit, base); err != nil {
				return nil, fmt.Errorf("%w: task lane base: expected a descendant of approved parent base %s, found %s", ErrRunConflict, parent.BaseCommit, base)
			}
			baseRebound = true
		}
		if lane.ParentRunID != parentID || lane.LaneTaskID != taskID || !baseRebound && (lane.ParentBinding != binding || lane.BaseCommit != base) {
			return nil, taskLaneIdentityMismatch(lane, parentID, taskID, base, binding)
		}
		_, active := e.activeRuns[current]
		if current == id {
			if !active && (lane.State == RunRunning || lane.State == RunCancelling) {
				return nil, fmt.Errorf("%w: orphan task lane requires explicit reconciliation", ErrRunBlocked)
			}
			return &lane, nil
		}
		// The current lane must be an earlier attempt of this task. Attempt
		// numbers between it and this one may be missing: a dispatch refused
		// before its lane opened leaves no lane, so nothing ran under them.
		if !earlierTaskLaneAttempt(parentID, taskID, current, rework) {
			return nil, fmt.Errorf("%w: task lane predecessor: expected an attempt before %d for task %q, found %q", ErrRunConflict, rework, taskID, current)
		}
		if !active && unstartedTaskLane(lane, taskID) {
			// A lane opened for an attempt that never started (its dispatch
			// was refused before any worker ran) is superseded, not resumed.
			if err := e.supersedeUnstartedTaskLane(ctx, lane, taskID); err != nil {
				return nil, err
			}
		} else if !active && orphanTaskLane(lane, taskID) {
			// A lane still recorded as running that no executor of this
			// runtime owns was interrupted by a restart. It is paused with its
			// worktree and evidence retained, and the next attempt opens.
			if err := e.pauseOrphanTaskLane(ctx, lane, taskID, "interrupted task lane superseded by a later attempt"); err != nil {
				return nil, err
			}
		} else if !active && stoppedTaskLane(lane, taskID) {
			// The run stopped during this attempt and its worker has ended.
			// Continue moved the task on, so the attempt closes with its
			// worktree and evidence retained, and the next one opens.
			if err := e.pauseOrphanTaskLane(ctx, lane, taskID, "stopped task lane superseded by a later attempt"); err != nil {
				return nil, err
			}
		} else if active || (lane.State != RunDonePendingVerification && lane.State != RunFailed && lane.State != RunPaused) {
			return nil, fmt.Errorf("%w: previous task lane attempt is %s", ErrRunBlocked, lane.State)
		}
	} else if rework > 0 {
		return nil, fmt.Errorf("%w: task lane predecessor: expected a previous attempt for task %q, found no lane", ErrRunConflict, taskID)
	}
	runs, err := e.store.ListRuns(ctx)
	if err != nil {
		return nil, err
	}
	active := 0
	for _, run := range runs {
		if run.RunID == parentID || run.RunID == id || run.State.IsTerminal() || run.State == RunDonePendingVerification {
			continue
		}
		if run.ParentRunID == "" {
			// Lane parents are summaries; their children below own admission.
			// A conventional active run still owns its unresolved task scopes.
			if len(run.TaskLanes) > 0 || (run.State != RunRunning && run.State != RunNeedsApproval && run.State != RunCancelling) {
				continue
			}
			for _, other := range run.Tasks {
				if !other.State.IsTerminal() && other.State != TaskCompletedPendingVerify {
					if err := laneScopeConflict(task, other); err != nil {
						return nil, err
					}
				}
			}
			active++
			continue
		}
		other := run.Tasks[run.LaneTaskID]
		if other.State == TaskCompletedPendingVerify || other.State.IsTerminal() {
			continue
		}
		active++
		if err := laneScopeConflict(task, other); err != nil {
			return nil, err
		}
	}
	if active >= e.cfg.MaxWorkers {
		return nil, fmt.Errorf("%w: task lane capacity exhausted", ErrRunBlocked)
	}
	// Completed dependency values are real snapshots of their owning runs.
	deps := make(map[string]TaskExecution)
	var collect func(string) error
	collect = func(id string) error {
		if _, ok := deps[id]; ok || parent.RetainedMerges[id] != "" {
			return nil
		}
		dep, err := e.store.GetRun(ctx, parent.TaskLanes[id])
		if err != nil {
			return fmt.Errorf("%w: dependency %s has no durable lane", ErrRunBlocked, id)
		}
		value, ok := dep.Tasks[id]
		original, exists := parent.Tasks[id]
		if !ok || !exists || dep.ParentRunID != parentID || dep.ParentBinding != taskLaneBinding(parent, original, dep.BaseCommit) || value.State != TaskCompletedPendingVerify || value.ResultCommit == "" {
			return fmt.Errorf("%w: dependency %s is not a checked completed lane", ErrRunBlocked, id)
		}
		deps[id] = value
		for _, nested := range value.Dependencies {
			if err := collect(nested); err != nil {
				return err
			}
		}
		return nil
	}
	for _, dep := range task.Dependencies {
		if err := collect(dep); err != nil {
			return nil, err
		}
	}
	lane, err := cloneExecutionRun(parent)
	if err != nil {
		return nil, err
	}
	lane.RunID = id
	lane.ParentRunID = parentID
	lane.ParentBinding = binding
	lane.TaskLanes = nil
	lane.TaskLaneStates = nil
	lane.ParallelCallsReserved = 0
	lane.ParallelRetriesReserved = 0
	lane.SelectedTask = taskID
	lane.LaneTaskID = taskID
	lane.BaseCommit = base
	lane.Version = 1
	lane.State = RunReady
	lane.CurrentPhase = PhaseInit
	lane.BudgetConsumed = BudgetUsage{}
	lane.Evidence = nil
	lane.EvidenceRecords = nil
	lane.ClaimRecords = nil
	lane.Failures = nil
	lane.Checkpoints = nil
	lane.ProviderCalls = nil
	task.RunID = id
	task.BaseCommit = base
	deps[taskID] = task
	lane.Tasks = deps
	// A interrupted parent-pointer write is repaired only by exact deterministic
	// identity, never by inferring authority from an arbitrary file or lane label.
	if orphan != nil {
		lane = *orphan
	} else if err = e.store.CreateRun(ctx, lane); err != nil {
		return nil, err
	}
	if parent.TaskLanes == nil {
		parent.TaskLanes = make(map[string]string)
	}
	parent.TaskLanes[taskID] = id
	parent.State = RunRunning
	parent.CurrentPhase = PhaseExecuting
	parent.EndedAt = nil
	if err = e.persistLaneSnapshotLocked(ctx, &parent); err != nil {
		return nil, err
	}
	return &lane, nil
}

func validateTaskLaneOrigin(task TaskExecution, exists bool, parentID, taskID, base string) error {
	switch {
	case !exists:
		return fmt.Errorf("%w: task lane parent task: expected %q, found no task", ErrRunInvalid, taskID)
	case task.RunID != parentID:
		return fmt.Errorf("%w: task lane parent task run_id: expected %q, found %q", ErrRunInvalid, parentID, task.RunID)
	case task.Attempts != 0:
		return fmt.Errorf("%w: task lane parent task attempts: expected 0, found %d", ErrRunInvalid, task.Attempts)
	case task.State != TaskPending:
		return fmt.Errorf("%w: task lane parent task state: expected %q, found %q", ErrRunInvalid, TaskPending, task.State)
	case task.BaseCommit != "" && task.BaseCommit != base:
		return fmt.Errorf("%w: task lane base_commit: expected %q, found %q", ErrRunInvalid, task.BaseCommit, base)
	}
	return nil
}

func taskLaneIdentityMismatch(lane ExecutionRun, parentID, taskID, base, binding string) error {
	const mismatch = "durable task lane binding differs"
	switch {
	case lane.ParentRunID != parentID:
		return fmt.Errorf("%w: %s (parent_run_id): expected %q, found %q", ErrRunConflict, mismatch, parentID, lane.ParentRunID)
	case lane.LaneTaskID != taskID:
		return fmt.Errorf("%w: %s (lane_task_id): expected %q, found %q", ErrRunConflict, mismatch, taskID, lane.LaneTaskID)
	case lane.BaseCommit != base:
		return fmt.Errorf("%w: %s (base_commit): expected %q, found %q", ErrRunConflict, mismatch, base, lane.BaseCommit)
	default:
		return fmt.Errorf("%w: %s (parent_binding): expected %q, found %q", ErrRunConflict, mismatch, binding, lane.ParentBinding)
	}
}

// Count a model call on the durable parent before invoking the provider. An
// abrupt interruption retains the count instead of hiding spent calls.
func (e *Engine) reserveTaskLaneAttempt(ctx context.Context, run ExecutionRun, task TaskExecution) error {
	if run.ParentRunID == "" {
		return nil
	}
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	e.laneCommitMu.Lock()
	defer e.laneCommitMu.Unlock()
	parent, err := e.store.GetRun(ctx, run.ParentRunID)
	if err != nil {
		return err
	}
	original, exists := parent.Tasks[task.TaskID]
	if !exists || run.ParentBinding != taskLaneBinding(parent, original, run.BaseCommit) {
		return ErrRunConflict
	}
	if parent.TaskLanes[task.TaskID] != run.RunID || parent.State.IsTerminal() {
		return fmt.Errorf("%w: task lane parent stopped or differs", ErrRunBlocked)
	}
	if parent.State == RunPaused {
		return errTaskLaneParentPaused
	}
	if err = e.ValidateRunGoal(ctx, parent); err != nil {
		return err
	}
	parent.ParallelCallsReserved++
	if run.BudgetConsumed.ModelCalls >= 1 {
		parent.ParallelRetriesReserved++
	}
	return e.persistLaneSnapshotLocked(ctx, &parent)
}

// Reconciliation does not claim a successful interrupted provider turn. Only a
// lane with no live native turn and no process-local executor can become paused;
// its preserved worktree and canonical task must be reviewed before a retry.
func (e *Engine) ReconcileTaskLane(ctx context.Context, id string, version int64) (*ExecutionRun, error) {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	if _, active := e.activeRuns[id]; active {
		return nil, ErrRunBlocked
	}
	run, err := e.store.GetRun(ctx, id)
	if err != nil {
		return nil, err
	}
	task := run.Tasks[run.LaneTaskID]
	if run.ParentRunID == "" || run.Version != version || run.State != RunRunning || task.NativeTurn != nil {
		return nil, ErrRunConflict
	}
	task.State = TaskPaused
	task.LastFailureReason = "interrupted task lane requires reviewed recovery"
	task.UpdatedAt = time.Now().UTC()
	run.Tasks[task.TaskID] = task
	run.State = RunPaused
	run.CurrentPhase = PhasePaused
	if err = e.persistRun(ctx, &run); err != nil {
		return nil, err
	}
	return &run, nil
}

// ReconcileOrphanTaskLane closes attempt rework of taskID when a restart
// interrupted it: the parent still points at that lane, the lane is recorded
// as running or cancelling, no executor of this engine owns it and no native
// provider turn is live. The lane is paused as a later attempt would pause it
// (pauseOrphanTaskLane): no result is claimed, and its worktree, evidence and
// reservations are kept. The caller must own the project's runtime lifecycle,
// so no other live runtime can be executing the lane. The next attempt
// (rework+1) may then open.
func (e *Engine) ReconcileOrphanTaskLane(ctx context.Context, parentID, taskID string, rework int) (*ExecutionRun, error) {
	if rework < 0 || rework > maxTaskLaneAttempts {
		return nil, fmt.Errorf("%w: task lane attempt %d out of range (0..%d)", ErrRunInvalid, rework, maxTaskLaneAttempts)
	}
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	e.laneCommitMu.Lock()
	defer e.laneCommitMu.Unlock()
	id := taskLaneID(parentID, taskID, rework)
	if _, active := e.activeRuns[id]; active {
		return nil, fmt.Errorf("%w: task lane is still executing", ErrRunBlocked)
	}
	if _, active := e.activeRuns[parentID]; active {
		return nil, fmt.Errorf("%w: whole parent is already executing", ErrRunBlocked)
	}
	parent, err := e.store.GetRun(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if parent.ParentRunID != "" || parent.TaskLanes[taskID] != id {
		return nil, fmt.Errorf("%w: interrupted lane is not the task's current attempt", ErrRunConflict)
	}
	lane, err := e.store.GetRun(ctx, id)
	if err != nil {
		return nil, err
	}
	if lane.ParentRunID != parentID || lane.LaneTaskID != taskID || !orphanTaskLane(lane, taskID) {
		return nil, fmt.Errorf("%w: task lane is not an interrupted attempt", ErrRunConflict)
	}
	if err = e.pauseOrphanTaskLane(ctx, lane, taskID, "interrupted task lane closed after a restart"); err != nil {
		return nil, err
	}
	closed, err := e.store.GetRun(ctx, id)
	if err != nil {
		return nil, err
	}
	return &closed, nil
}

func (e *Engine) validateTaskLaneExecution(run ExecutionRun) error {
	if len(run.TaskLanes) > 0 {
		return fmt.Errorf("%w: parent has isolated task lanes; select the exact task lane", ErrRunBlocked)
	}
	return nil
}

// ValidateTaskLaneBinding is a read-only admission check for trusted surfaces.
// It accepts only an original lane whose immutable owning parent is still live.
func (e *Engine) ValidateTaskLaneBinding(ctx context.Context, id string) error {
	return e.validateTaskLaneBinding(ctx, id, false)
}

// ValidateCompletedTaskLaneBinding is ValidateTaskLaneBinding for a historical
// record of a finished lane: the parent may already be DONE_PENDING_VERIFICATION
// because its last lane completed. Cancelled, failed, paused or rebound
// parents still refuse, and every identity is checked exactly as before.
func (e *Engine) ValidateCompletedTaskLaneBinding(ctx context.Context, id string) error {
	return e.validateTaskLaneBinding(ctx, id, true)
}

func (e *Engine) validateTaskLaneBinding(ctx context.Context, id string, completedParent bool) error {
	e.laneCommitMu.Lock()
	defer e.laneCommitMu.Unlock()
	child, err := e.store.GetRun(ctx, id)
	if err != nil {
		return err
	}
	parent, err := e.store.GetRun(ctx, child.ParentRunID)
	if err != nil {
		return err
	}
	original, exists := parent.Tasks[child.LaneTaskID]
	root, rootErr := filepath.EvalSymlinks(e.cfg.ProjectRoot)
	parentEnded := parent.State.IsTerminal() && !(completedParent && parent.State == RunDonePendingVerification)
	if child.ParentRunID == "" || !exists || parentEnded || parent.State == RunPaused || parent.State == RunCancelling || parent.TaskLanes[child.LaneTaskID] != child.RunID || child.ParentBinding != taskLaneBinding(parent, original, child.BaseCommit) || rootErr != nil || root != parent.Provenance.RepoRoot || child.Provenance.RepoRoot != parent.Provenance.RepoRoot {
		return ErrRunConflict
	}
	if child.ProjectID != parent.ProjectID || child.SessionID != parent.SessionID || child.GoalID != parent.GoalID || child.GoalRevision != parent.GoalRevision || child.PlanID != parent.PlanID || child.PlanVersion != parent.PlanVersion || child.Mode != plan.ModeUltra || child.Delivery != DeliveryPreserveBranch || parent.Mode != plan.ModeUltra || parent.Delivery != DeliveryPreserveBranch {
		return ErrRunConflict
	}
	task, exists := child.Tasks[child.LaneTaskID]
	if !exists || task.TaskID != original.TaskID || task.CanonicalTaskID != original.CanonicalTaskID || task.AssignedHarness != original.AssignedHarness || task.AssignedModel != original.AssignedModel || task.Description != original.Description {
		return ErrRunConflict
	}
	return nil
}

func (e *Engine) controlTaskLanes(ctx context.Context, parent ExecutionRun, operation string) error {
	if parent.ParentRunID != "" || len(parent.TaskLanes) == 0 || operation == "resume" {
		return nil
	}
	var result error
	for _, id := range parent.TaskLanes {
		err := e.controlTaskLane(ctx, parent.RunID, id, operation)
		// A lane saves its own progress meanwhile. The parent already carries
		// the order, so the lane may not miss it: read it again.
		for try := 0; try < 50 && errors.Is(err, ErrRunConflict); try++ {
			err = e.controlTaskLane(ctx, parent.RunID, id, operation)
		}
		result = errors.Join(result, err)
	}
	return result
}

func (e *Engine) controlTaskLane(ctx context.Context, parentID, id, operation string) error {
	run, err := e.store.GetRun(ctx, id)
	if err != nil {
		return err
	}
	if run.ParentRunID != parentID {
		return ErrRunConflict
	}
	if run.State.IsTerminal() || run.State == RunDonePendingVerification ||
		operation == "interrupt" && run.State != RunRunning ||
		operation == "pause" && run.State != RunRunning && run.State != RunNeedsApproval {
		return nil
	}
	_, err = e.controlRunLocked(ctx, id, operation, run.Version)
	return err
}

func (e *Engine) SetTaskLaneParent(ctx context.Context, id, base string) error {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	e.laneCommitMu.Lock()
	defer e.laneCommitMu.Unlock()
	run, err := e.store.GetRun(ctx, id)
	if err != nil {
		return err
	}
	if run.Mode != plan.ModeUltra || run.ParentRunID != "" || base == "" {
		return ErrRunInvalid
	}
	if run.Delivery == DeliveryPreserveBranch && run.BaseCommit == base {
		return nil
	}
	if run.State != RunReady || len(run.TaskLanes) > 0 {
		return ErrRunConflict
	}
	run.Delivery = DeliveryPreserveBranch
	run.BaseCommit = base
	return e.persistLaneSnapshotLocked(ctx, &run)
}

// This lock covers both parent control and child settlement. A cancelled parent
// can never race a later child result into an accepted completion. Each child
// keeps its own native revision; the parent stores only honest summary receipts.
func (e *Engine) persistTaskLaneRun(ctx context.Context, run *ExecutionRun) (bool, error) {
	if run.ParentRunID == "" && len(run.TaskLanes) == 0 {
		return false, nil
	}
	e.laneCommitMu.Lock()
	defer e.laneCommitMu.Unlock()
	var parent ExecutionRun
	var err error
	if run.ParentRunID != "" {
		parent, err = e.store.GetRun(ctx, run.ParentRunID)
		if err != nil {
			return true, err
		}
		if parent.TaskLanes[run.LaneTaskID] != run.RunID {
			return true, ErrRunConflict
		}
		if parent.State != RunCancelled && parent.State != RunCancelling {
			original, exists := parent.Tasks[run.LaneTaskID]
			if !exists || run.ParentBinding != taskLaneBinding(parent, original, run.BaseCommit) {
				return true, ErrRunConflict
			}
		}
		if parent.State == RunCancelled || parent.State == RunCancelling {
			task := run.Tasks[run.LaneTaskID]
			task.State = TaskCancelled
			task.LastFailureReason = "owning parent cancelled"
			run.Tasks[task.TaskID] = task
			run.State = RunCancelled
			run.CurrentPhase = PhaseTerminated
		}
	}
	if err = e.store.UpdateRun(ctx, *run); err != nil {
		return true, err
	}
	run.Version++
	run.UpdatedAt = time.Now().UTC()
	if run.ParentRunID == "" {
		return true, nil
	}
	if parent.TaskLaneStates == nil {
		parent.TaskLaneStates = make(map[string]TaskExecutionState)
	}
	parent.BudgetConsumed = BudgetUsage{}
	all := len(parent.TaskLanes)+len(parent.RetainedMerges) == len(parent.Tasks)
	for taskID, id := range parent.TaskLanes {
		child, err := e.store.GetRun(ctx, id)
		if err != nil {
			return true, err
		}
		if child.ParentRunID != parent.RunID {
			return true, ErrRunConflict
		}
		task := child.Tasks[taskID]
		parent.TaskLaneStates[taskID] = task.State
		attempts, err := e.taskLaneAttempts(ctx, parent.RunID, taskID, child)
		if err != nil {
			return true, err
		}
		for _, attempt := range attempts {
			parent.BudgetConsumed.ModelCalls += attempt.BudgetConsumed.ModelCalls
			parent.BudgetConsumed.InputTokens += attempt.BudgetConsumed.InputTokens
			parent.BudgetConsumed.OutputTokens += attempt.BudgetConsumed.OutputTokens
		}
		if task.State != TaskCompletedPendingVerify {
			all = false
		}
	}
	if all && parent.State == RunRunning {
		parent.State = RunDonePendingVerification
		parent.CurrentPhase = PhaseCompletedPending
		now := time.Now().UTC()
		parent.EndedAt = &now
	}
	return true, e.store.UpdateRun(ctx, parent)
}

// maxTaskLaneAttempts bounds the attempt identities of one task's lanes. It
// is not a rework budget: every attempt opens its own lane, and attempts that
// are never rework (an infrastructure retry, an attempt whose dispatch was
// refused, an interrupted lane closed after a restart) advance the number
// too. The Marshal rework limit is counted separately and is far lower; this
// bound only keeps identity searches finite. It was 16, and a task that met
// a run of infrastructure failures exhausted it with no rework at all, after
// which every later attempt of the task was refused.
const maxTaskLaneAttempts = 1024

// taskLaneAttempts returns every attempt lane of a task up to and including
// current, so the parent's budget keeps the calls of returned attempts.
func (e *Engine) taskLaneAttempts(ctx context.Context, parentID, taskID string, current ExecutionRun) ([]ExecutionRun, error) {
	for n := 0; n <= maxTaskLaneAttempts; n++ {
		if taskLaneID(parentID, taskID, n) != current.RunID {
			continue
		}
		attempts := make([]ExecutionRun, 0, n+1)
		for k := 0; k < n; k++ {
			earlier, err := e.store.GetRun(ctx, taskLaneID(parentID, taskID, k))
			if errors.Is(err, ErrRunNotFound) {
				continue // refused before its lane opened; nothing ran
			}
			if err != nil {
				return nil, err
			}
			attempts = append(attempts, earlier)
		}
		return append(attempts, current), nil
	}
	return []ExecutionRun{current}, nil
}

func (e *Engine) persistLaneSnapshotLocked(ctx context.Context, run *ExecutionRun) error {
	if err := e.store.UpdateRun(ctx, *run); err != nil {
		return err
	}
	run.Version++
	run.UpdatedAt = time.Now().UTC()
	return nil
}

func privateTaskAssignment(assignments plan.AssignmentPlan, task plan.Task) (string, bool) {
	for _, assignment := range assignments.Assignments {
		if assignment.Independent {
			continue
		}
		for _, id := range assignment.Tasks {
			if id == task.ID && assignment.Harness != "" && (task.Role == "" || string(assignment.Role) == task.Role) {
				return executionHarnessName(assignment.Harness), true
			}
		}
	}
	return "", false
}

// Profiles retain their probed identity; executable workers use the registered
// governed harness name. Only the explicitly supported native aliases translate.
func executionHarnessName(name string) string {
	switch name {
	case "claude-code":
		return "claude"
	case "antigravity":
		return "agy"
	}
	return name
}

func producerAssignmentAllowed(assignment plan.Assignment) bool { return !assignment.Independent }
func (e *Engine) settleCancelledTaskLane(run ExecutionRun, task TaskExecution, lease *Lease) {
	if run.ParentRunID != "" && lease != nil {
		_ = e.leases.ReleaseLease(lease.LeaseID, lease.AgentID, nowUTC())
	}
}

// Called under operationMu: a parent remains executing until its own admitted
// children settle, even after a stop is durably recorded on the parent.
func (e *Engine) taskLanesExecuting(runID string) bool {
	parent, err := e.store.GetRun(context.Background(), runID)
	if err != nil {
		return false
	}
	for _, id := range parent.TaskLanes {
		if _, live := e.activeRuns[id]; live {
			return true
		}
	}
	return false
}

// unstartedTaskLane reports a lane whose task attempt never started.
func unstartedTaskLane(lane ExecutionRun, taskID string) bool {
	task, ok := lane.Tasks[taskID]
	return ok && lane.State == RunReady && task.State == TaskPending && task.Attempts == 0 && task.StartedAt == nil && task.WorktreePath == "" && task.ResultCommit == ""
}

// earlierTaskLaneAttempt reports whether lane is the identity of an attempt of
// taskID numbered below rework.
func earlierTaskLaneAttempt(parentID, taskID, lane string, rework int) bool {
	for k := rework - 1; k >= 0; k-- {
		if lane == taskLaneID(parentID, taskID, k) {
			return true
		}
	}
	return false
}

// orphanTaskLane reports a lane recorded as running or cancelling without a
// live native turn. The caller has already checked that no executor of this
// runtime owns it.
func orphanTaskLane(lane ExecutionRun, taskID string) bool {
	task, ok := lane.Tasks[taskID]
	return ok && (lane.State == RunRunning || lane.State == RunCancelling) && task.NativeTurn == nil
}

// stoppedTaskLane reports a lane whose attempt ended without a result because
// the run stopped: still paused, or made ready again by Continue. A lane
// stopped while its task was being prepared is paused without the operator's
// mark, so the mark is not asked for. The caller has already checked that no
// executor of this runtime owns it. A lane that waits for a reviewed recovery
// (TaskPaused) or an approval is not one.
func stoppedTaskLane(lane ExecutionRun, taskID string) bool {
	task, ok := lane.Tasks[taskID]
	return ok && (lane.State == RunReady || lane.State == RunPaused) && task.NativeTurn == nil &&
		(task.State == TaskPending || task.State == TaskReady || task.State == TaskRunning)
}

// pauseOrphanTaskLane pauses an interrupted lane as ReconcileTaskLane does; it
// claims no result and keeps the lane's worktree and evidence. The caller
// holds laneCommitMu, so the lane is written to the store directly.
func (e *Engine) pauseOrphanTaskLane(ctx context.Context, lane ExecutionRun, taskID, reason string) error {
	task := lane.Tasks[taskID]
	if !task.State.IsTerminal() {
		// Failed, as an interrupted attempt is recorded elsewhere: the lane
		// no longer holds its scope against the attempt that supersedes it.
		task.State = TaskFailed
	}
	task.LastFailureReason = reason
	task.UpdatedAt = time.Now().UTC()
	lane.Tasks[taskID] = task
	lane.State = RunPaused
	lane.CurrentPhase = PhasePaused
	// Continue resumes only what is still stopped, never a closed attempt.
	lane.StoppedByOperator = false
	return e.store.UpdateRun(ctx, lane)
}

// supersedeUnstartedTaskLane cancels a never-started lane so a later attempt
// can open its own; nothing ran in it, so no evidence is discarded.
func (e *Engine) supersedeUnstartedTaskLane(ctx context.Context, lane ExecutionRun, taskID string) error {
	task := lane.Tasks[taskID]
	task.State = TaskCancelled
	task.LastFailureReason = "superseded before start by a later attempt"
	task.UpdatedAt = time.Now().UTC()
	lane.Tasks[taskID] = task
	now := time.Now().UTC()
	lane.State = RunCancelled
	lane.CurrentPhase = PhaseTerminated
	lane.EndedAt = &now
	return e.store.UpdateRun(ctx, lane)
}

// RelocateTaskLanes follows an owner-confirmed move of the approved checkout.
// Only the current parent and its exact children move. Write the parent last
// so an interrupted move can verify and finish already relocated children.
func (e *Engine) RelocateTaskLanes(ctx context.Context, id string, version int64, old string) (*ExecutionRun, error) {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	e.laneCommitMu.Lock()
	defer e.laneCommitMu.Unlock()
	parent, err := e.store.GetRun(ctx, id)
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(e.cfg.ProjectRoot)
	if _, live := e.activeRuns[id]; err != nil || live || parent.Version != version || parent.ParentRunID != "" || parent.Provenance.RepoRoot != old || old == "" || root == old || parent.Mode != plan.ModeUltra || parent.Delivery != DeliveryPreserveBranch {
		return nil, ErrIsolationCompromised
	}
	moved := parent
	moved.Provenance.RepoRoot = root
	var updates []ExecutionRun
	for taskID, laneID := range parent.TaskLanes {
		lane, err := e.store.GetRun(ctx, laneID)
		if err != nil {
			return nil, err
		}
		task, ok := parent.Tasks[taskID]
		if _, live := e.activeRuns[laneID]; live || !ok || lane.ParentRunID != id || lane.LaneTaskID != taskID || lane.ProjectID != parent.ProjectID || lane.PlanID != parent.PlanID || lane.PlanVersion != parent.PlanVersion || lane.Tasks[taskID].NativeTurn != nil {
			return nil, ErrRunConflict
		}
		next := taskLaneBinding(moved, task, lane.BaseCommit)
		if lane.Provenance.RepoRoot == root && lane.ParentBinding == next {
			continue
		}
		if lane.Provenance.RepoRoot != old || lane.ParentBinding != taskLaneBinding(parent, task, lane.BaseCommit) {
			return nil, fmt.Errorf("%w: moved lane %s differs from its parent", ErrRunConflict, taskID)
		}
		// A completed sibling is evidence for both the next worker and
		// final verification. Check the moved branch against its recorded
		// result without opening any path under the former project root.
		child, exists := lane.Tasks[taskID]
		if !exists || child.RunID != laneID || child.TaskID != taskID {
			return nil, ErrRunConflict
		}
		if child.WorktreePath != "" {
			relative := filepath.Join(statepath.DirName, "branches", taskWorktreeID(lane, child))
			if child.WorktreePath != filepath.Join(old, relative) {
				return nil, ErrIsolationCompromised
			}
			child.WorktreePath = filepath.Join(root, relative)
			if err = e.requiredSnapshotWorkspace(root, lane, child); err != nil {
				return nil, err
			}
			if child.State == TaskCompletedPendingVerify {
				if err = requiredCompletionRetainedWorkspace(ctx, root, child); err != nil {
					return nil, err
				}
			}
			lane.Tasks[taskID] = child
		}
		lane.Provenance.RepoRoot = root
		lane.ParentBinding = next
		updates = append(updates, lane)
	}
	for _, lane := range updates {
		if err = e.persistLaneSnapshotLocked(ctx, &lane); err != nil {
			return nil, err
		}
	}
	if err = e.persistLaneSnapshotLocked(ctx, &moved); err != nil {
		return nil, err
	}
	return &moved, nil
}
