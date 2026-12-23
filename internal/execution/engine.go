package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/worktree"
)

var errTaskLaneParentPaused = fmt.Errorf("%w: task lane parent paused", ErrRunBlocked)

// EngineConfig configures the Governed Execution Engine.
type EngineConfig struct {
	ProjectRoot string
	MaxWorkers  int
	DefaultTTL  time.Duration
	// HarnessAdmission is trusted local composition, fixed at construction.
	// It cannot be replaced by registration, a task name, or serialized data.
	HarnessAdmission func(WorkerHarness) error `json:"-"`
	// WorkerLeaseTTL overrides WorkerLeaseTTL for one engine; zero keeps it.
	WorkerLeaseTTL time.Duration `json:"-"`
}

// Engine coordinates governed execution across gate, scheduler, leases, harnesses, and journal.
type Engine struct {
	mu sync.RWMutex
	// startedAt is when this runtime process created the engine. Leases are
	// process-local: one recorded on a task that finished before this time
	// belonged to an earlier process and cannot be held now.
	startedAt time.Time
	// operationMu serializes admission to workspace-affecting operations.
	// activeRuns is process-local execution liveness; durable run/task state is
	// checked as well before rollback. Together they prevent a second ExecuteRun
	// and a restore racing the worker that is changing the same workspace.
	operationMu      sync.Mutex
	turnCancels      map[string]context.CancelFunc
	stoppingTurns    map[string]bool
	laneCommitMu     sync.Mutex
	activeRuns       map[string]struct{}
	cfg              EngineConfig
	planReader       PlanReader
	goalReader       GoalReader
	gate             *EntryGate
	store            RunStore
	journal          JournalStore
	leases           *LeaseManager
	scheduler        *Scheduler
	approvals        *ApprovalManager
	worktrees        *WorktreeManager
	checkpoints      *CheckpointEngine
	oracle           *EvidenceOracle
	reaper           *ProcessReaper
	harnesses        map[string]WorkerHarness
	harnessAdmission func(WorkerHarness) error
	cachedPlan       map[string]plan.ExecutionPlan
	cachedGoal       map[string]model.GoalContract
	cachedHandoff    map[string]plan.Handoff
}

// NewEngine creates a standalone Engine for tests. Only it registers the
// simulated "mock" harness; the production constructor never does.
func NewEngine(cfg EngineConfig, store RunStore, journal JournalStore) (*Engine, error) {
	eng, err := NewEngineWithReaders(cfg, store, journal, nil, nil)
	if err != nil {
		return nil, err
	}
	eng.RegisterHarness(NewMockHarness("mock", nil))
	return eng, nil
}

// NewEngineWithReaders creates an execution Engine with optional external PlanReader and GoalReader.
func NewEngineWithReaders(cfg EngineConfig, store RunStore, journal JournalStore, pReader PlanReader, gReader GoalReader) (*Engine, error) {
	if cfg.MaxWorkers <= 0 {
		cfg.MaxWorkers = 4
	}
	if cfg.DefaultTTL <= 0 {
		cfg.DefaultTTL = 10 * time.Minute
	}

	if store == nil {
		store = NewMemoryRunStore()
	}
	if journal == nil {
		journal = NewMemoryJournalStore()
	}

	wtManager, err := NewWorktreeManager(cfg.ProjectRoot)
	if err != nil {
		return nil, fmt.Errorf("failed to init worktree manager: %w", err)
	}

	cpEngine, err := NewCheckpointEngine(cfg.ProjectRoot)
	if err != nil {
		return nil, fmt.Errorf("failed to init checkpoint engine: %w", err)
	}

	if pReader == nil {
		pReader = NewMemoryPlanReader()
	}
	if gReader == nil {
		gReader = NewMemoryGoalReader()
	}
	gate := NewEntryGate(pReader, gReader)

	lm := NewLeaseManager()
	eng := &Engine{
		startedAt:        time.Now().UTC(),
		cfg:              cfg,
		harnessAdmission: cfg.HarnessAdmission,
		planReader:       pReader,
		goalReader:       gReader,
		gate:             gate,
		store:            store,
		journal:          journal,
		leases:           lm,
		scheduler:        NewScheduler(cfg.MaxWorkers, lm),
		approvals:        NewApprovalManager(filepath.Join(cfg.ProjectRoot, statepath.DirName, "approvals")),
		worktrees:        wtManager,
		checkpoints:      cpEngine,
		oracle:           NewEvidenceOracle(),
		reaper:           NewProcessReaper(),
		harnesses:        make(map[string]WorkerHarness),
		cachedPlan:       make(map[string]plan.ExecutionPlan),
		cachedGoal:       make(map[string]model.GoalContract),
		cachedHandoff:    make(map[string]plan.Handoff),
		activeRuns:       make(map[string]struct{}),
	}

	// Register default harnesses
	eng.RegisterHarness(NewClaudeNativeHarness(""))
	eng.RegisterHarness(NewCodexNativeHarness(""))
	eng.RegisterHarness(NewOpenCodeNativeHarness(""))
	eng.RegisterHarness(NewAntigravityNativeHarness(""))

	return eng, nil
}

// ApprovalManager returns the engine's approval manager.
func (e *Engine) ApprovalManager() *ApprovalManager {
	return e.approvals
}

// EvidenceOracle returns the engine's evidence oracle.
func (e *Engine) EvidenceOracle() *EvidenceOracle {
	return e.oracle
}

// RunStore returns the engine's run store.
func (e *Engine) RunStore() RunStore {
	return e.store
}

// RegisterHarness registers a worker execution harness.
func (e *Engine) RegisterHarness(h WorkerHarness) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.harnesses[h.Name()] = h
}

// GetHarness retrieves a harness by name.
func (e *Engine) GetHarness(name string) (WorkerHarness, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if h, ok := e.harnesses[name]; ok {
		return h, nil
	}
	// A provider chosen by Process 04 must not silently become a simulated
	// worker.  Test-only callers may request the explicit "mock" harness, but
	// a missing production route is a fail-closed execution error.
	return nil, fmt.Errorf("%w: harness %q is not registered", ErrRunBlocked, name)
}

// InitializeRun validates entrance gating, creates the ExecutionRun, and records the initial event.
func (e *Engine) InitializeRun(ctx context.Context, h plan.Handoff, g model.GoalContract, p plan.ExecutionPlan, retained ...RetainedPlanWork) (*ExecutionRun, error) {
	now := time.Now().UTC()

	// Seed readers for gating verification if using memory implementations
	if mpr, ok := e.planReader.(*MemoryPlanReader); ok {
		mpr.AddPlan(p)
	}
	if mgr, ok := e.goalReader.(*MemoryGoalReader); ok {
		mgr.AddGoal(g)
	}

	// 1. Validate Entry Gate
	if err := e.gate.ValidateHandoff(ctx, h, now); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRunBlocked, err)
	}

	// 2. Validate target paths against project root
	for _, t := range h.Tasks {
		if err := e.worktrees.ValidateTargetPaths(t.Paths); err != nil {
			return nil, err
		}
	}

	// 3. Create ExecutionRun
	prov := RunProvenance{
		RepoRoot: e.cfg.ProjectRoot,
	}
	run, err := NewRunFromHandoff(h, now, prov)
	if err != nil {
		return nil, err
	}
	if len(retained) > 0 {
		if len(retained) != 1 || !fullMergeResult(retained[0].BaseCommit) {
			return nil, ErrRunInvalid
		}
		for taskID, commit := range retained[0].Merges {
			if _, exists := run.Tasks[taskID]; !exists || !fullMergeResult(commit) {
				return nil, fmt.Errorf("%w: invalid retained merge for task %s", ErrRunInvalid, taskID)
			}
		}
		run.RetainedMerges = retained[0].Merges
		if len(run.RetainedMerges) == len(run.Tasks) {
			run.BaseCommit, run.Delivery = retained[0].BaseCommit, DeliveryPreserveBranch
			run.State, run.CurrentPhase, run.EndedAt = RunDonePendingVerification, PhaseCompletedPending, &now
		}
	}
	if g.SessionID != "" {
		run.SessionID = g.SessionID
	}
	if g.ID != "" {
		run.GoalID = g.ID
	}

	existingHard := make(map[string]bool)
	for _, hc := range run.HardConstraints {
		existingHard[hc] = true
	}
	for _, c := range g.Constraints {
		if c.IsHard && !existingHard[c.Text] {
			run.HardConstraints = append(run.HardConstraints, c.Text)
			existingHard[c.Text] = true
		}
	}

	// Capture initial baseline checkpoint if checkpoint engine is active
	if e.checkpoints != nil {
		if cp, err := e.checkpoints.CaptureCheckpoint(ctx, run.RunID, "baseline", "Initial baseline checkpoint"); err == nil {
			run.Checkpoints = append(run.Checkpoints, cp)
		}
	}

	if err := e.store.CreateRun(ctx, run); err != nil {
		return nil, fmt.Errorf("failed to save run: %w", err)
	}

	// Persist plan and goal alongside the run for cross-process execution
	if e.cfg.ProjectRoot != "" {
		runDir := filepath.Join(e.cfg.ProjectRoot, statepath.DirName, "runs")
		_ = os.MkdirAll(runDir, 0755)
		planBytes, _ := json.MarshalIndent(p, "", "  ")
		_ = os.WriteFile(filepath.Join(runDir, run.RunID+"_plan.json"), planBytes, 0644)
		goalBytes, _ := json.MarshalIndent(g, "", "  ")
		_ = os.WriteFile(filepath.Join(runDir, run.RunID+"_goal.json"), goalBytes, 0644)
	}

	e.mu.Lock()
	e.cachedPlan[run.RunID] = p
	e.cachedGoal[run.RunID] = g
	e.cachedHandoff[run.RunID] = h
	e.mu.Unlock()

	// 4. Log Journal Event
	_, _ = e.journal.Append(JournalEvent{
		RunID:       run.RunID,
		Timestamp:   now,
		Actor:       "MARSHAL_ENGINE",
		EventType:   "RUN_INITIALIZED",
		StateBefore: "",
		StateAfter:  string(run.State),
		Summary:     fmt.Sprintf("Run %s initialized under plan %s", run.RunID, run.PlanID),
	})

	return &run, nil
}

// SetPreserveBranch enables branch delivery for one run before execution.
func (e *Engine) SetPreserveBranch(ctx context.Context, runID, baseCommit string) error {
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	if run.State != RunReady || baseCommit == "" {
		return fmt.Errorf("%w: branch delivery requires a ready run and base commit", ErrRunInvalid)
	}
	run.Delivery = DeliveryPreserveBranch
	run.BaseCommit = baseCommit
	return e.persistRun(ctx, &run)
}

// ExecuteRun runs all tasks in DAG order under governance until completion or pause.
func (e *Engine) ExecuteRun(ctx context.Context, runID string) (*ExecutionRun, error) {
	return e.executeRun(ctx, runID, -1, "", "")
}

// ExecuteTaskBound runs one approved plan task under the same Process 05
// governance as ExecuteRun. The base is the exact commit the caller will
// review; sibling tasks remain untouched until separately admitted.
func (e *Engine) ExecuteTaskBound(ctx context.Context, runID, taskID, baseCommit string) (*ExecutionRun, error) {
	if taskID == "" || baseCommit == "" {
		return nil, fmt.Errorf("%w: task and base commit are required", ErrRunInvalid)
	}
	return e.executeRun(ctx, runID, -1, taskID, baseCommit)
}

// ExecuteRunExpected executes only the exact durable run revision the caller
// reviewed. It also shares duplicate-execution admission with ExecuteRun.
func (e *Engine) ExecuteRunExpected(ctx context.Context, runID string, expectedVersion int64) (*ExecutionRun, error) {
	if expectedVersion < 0 {
		return nil, fmt.Errorf("%w: expected run version is required", ErrRunInvalid)
	}
	return e.executeRun(ctx, runID, expectedVersion, "", "")
}

func (e *Engine) executeRun(ctx context.Context, runID string, expectedVersion int64, selectedTask, taskBase string) (*ExecutionRun, error) {
	e.operationMu.Lock()
	if _, running := e.activeRuns[runID]; running {
		e.operationMu.Unlock()
		return nil, fmt.Errorf("%w: run %s is already executing", ErrInvalidStateTransition, runID)
	}
	e.activeRuns[runID] = struct{}{}
	e.operationMu.Unlock()
	defer func() {
		e.operationMu.Lock()
		delete(e.activeRuns, runID)
		delete(e.stoppingTurns, runID)
		e.operationMu.Unlock()
	}()

	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.StoppedByOperator && run.State == RunPaused {
		return &run, fmt.Errorf("%w: run is stopped by the operator", ErrRunBlocked)
	}
	if err := e.validateTaskLaneExecution(run); err != nil {
		return &run, err
	}
	if err := e.ValidateRunGoal(ctx, run); err != nil {
		return &run, err
	}
	if expectedVersion >= 0 && run.Version != expectedVersion {
		return nil, fmt.Errorf("%w: run %s moved from version %d to %d",
			ErrInvalidStateTransition, runID, expectedVersion, run.Version)
	}
	if run.State.IsTerminal() {
		return &run, fmt.Errorf("%w: cannot execute terminal run in state %s", ErrInvalidStateTransition, run.State)
	}
	if len(run.RetainedMerges) != 0 && (selectedTask == "" || run.RetainedMerges[selectedTask] != "") {
		return &run, fmt.Errorf("%w: amended execution requires selecting a task without a retained merge", ErrRunInvalid)
	}
	if selectedTask != "" {
		if run.Delivery != DeliveryPreserveBranch || run.BaseCommit == "" {
			return &run, fmt.Errorf("%w: selected task requires preserve-branch delivery", ErrRunInvalid)
		}
		task, ok := run.Tasks[selectedTask]
		if !ok || (task.BaseCommit != "" && task.BaseCommit != taskBase) {
			return &run, fmt.Errorf("%w: selected task or base commit differs", ErrRunInvalid)
		}
		if err := e.verifyRetainedDependencies(ctx, run, task, taskBase); err != nil {
			return &run, err
		}
		if task.State == TaskCompletedPendingVerify {
			return &run, nil
		}
		if task.State.IsTerminal() {
			return &run, fmt.Errorf("%w: selected task is %s", ErrInvalidStateTransition, task.State)
		}
		// Extreme: a TASK_EXECUTE approval that expired unanswered does not
		// stop the lane; the task returns to pending and this round requests a
		// fresh approval.
		if run.State == RunNeedsApproval && run.CurrentPhase == PhaseAwaitingApproval && run.SelectedTask == selectedTask && task.NativeTurn == nil && task.BaseCommit == taskBase && e.renewExpiredTaskApproval(run, &task, time.Now().UTC()) {
			run.Tasks[selectedTask] = task
			if err := e.persistRun(ctx, &run); err != nil {
				return &run, err
			}
		}
		// A Stop between the request and the runtime's own grant leaves the
		// request open. The approved plan covers it now as it did then.
		if task.State == TaskNeedsApproval && task.BaseCommit == taskBase && e.grantOpenPlanTask(ctx, &run, &task) {
			if err := e.persistRun(ctx, &run); err != nil {
				return &run, err
			}
		}
		// Re-entering an idle task lane must preserve its existing approval
		// wait. The scheduler cannot dispatch NEEDS_APPROVAL tasks, so marking
		// this run RUNNING would invent provider activity and lose the wait
		// receipt. Only the canonical approval path may make the task ready.
		if task.State == TaskNeedsApproval {
			if task.ApprovalID == "" || task.BaseCommit != taskBase || run.SelectedTask != selectedTask {
				return &run, fmt.Errorf("%w: selected approval wait binding missing", ErrRunInvalid)
			}
			approval, err := e.approvals.GetApproval(task.ApprovalID)
			if err != nil {
				return &run, err
			}
			if approval.RunID != run.RunID || approval.TaskID != selectedTask || approval.PlanID != run.PlanID || approval.PlanVersion != run.PlanVersion {
				return &run, fmt.Errorf("%w: selected task approval binding differs", ErrRunInvalid)
			}
			if approval.Status == ApprovalApproved || approval.Status == ApprovalConsumed {
				return &run, fmt.Errorf("%w: approved task still awaits canonical readiness", ErrInvalidStateTransition)
			}
			if run.State != RunNeedsApproval || run.CurrentPhase != PhaseAwaitingApproval {
				if run.State != RunRunning || run.CurrentPhase != PhaseExecuting || task.NativeTurn != nil || IsNativeProviderApproval(approval.OperationType) {
					return &run, fmt.Errorf("%w: approval wait requires explicit reconciliation", ErrInvalidStateTransition)
				}
				run.State, run.CurrentPhase = RunNeedsApproval, PhaseAwaitingApproval
				if err := e.persistRun(ctx, &run); err != nil {
					return &run, err
				}
			}
			if approval.Status != ApprovalRequested || (approval.ExpiresAt != nil && !time.Now().UTC().Before(*approval.ExpiresAt)) {
				return &run, fmt.Errorf("%w: selected task approval is %s or expired", ErrApprovalTOCTOUViolation, approval.Status)
			}
			return &run, nil
		}
		replay := worktree.TaskReplay(ctx, selectedTask)
		if replay != nil && replay.Owner && task.NativeTurn == nil && task.InterruptedAttempt == task.Attempts {
			// No worker of this attempt has started, and it gets a worktree of its
			// own. The owner may have changed the work since the last one.
			if task.WorktreePath != "" {
				task.LastWorktree = task.WorktreePath
			}
			task.RebuildReplay, task.WorktreePath = nil, ""
		}
		if replay != nil && (replay.Onto != taskBase || task.RebuildReplay != nil && *task.RebuildReplay != *replay) {
			return &run, fmt.Errorf("%w: selected task rebuild source differs", ErrRunInvalid)
		}
		if task.BaseCommit == "" || run.SelectedTask != selectedTask || replay != nil && task.RebuildReplay == nil {
			task.BaseCommit = taskBase
			if replay != nil {
				task.RebuildReplay = replay
			}
			run.Tasks[selectedTask] = task
			run.SelectedTask = selectedTask
			if err := e.persistRun(ctx, &run); err != nil {
				return &run, err
			}
		}
	}

	run.State = RunRunning
	run.CurrentPhase = PhaseExecuting
	run.UpdatedAt = time.Now().UTC()
	if err := e.persistRun(ctx, &run); err != nil {
		return nil, err
	}

	// Restore the oracle from the same durable run revision on continuation.
	for _, ev := range run.EvidenceRecords {
		if _, exists := e.oracle.GetEvidence(ev.EvidenceID); exists == nil {
			continue
		}
		if _, err := e.oracle.RecordEvidence(ev); err != nil {
			return nil, err
		}
	}
	for _, claim := range run.ClaimRecords {
		if _, err := e.oracle.RecordClaim(claim); err != nil {
			return nil, err
		}
	}
	e.mu.RLock()
	g := e.cachedGoal[runID]
	p := e.cachedPlan[runID]
	e.mu.RUnlock()

	runDir := ""
	if e.cfg.ProjectRoot != "" {
		runDir = filepath.Join(e.cfg.ProjectRoot, statepath.DirName, "runs")
	}

	if p.ID == "" && runDir != "" {
		if data, err := os.ReadFile(filepath.Join(runDir, runID+"_plan.json")); err == nil {
			var loadedPlan plan.ExecutionPlan
			if err := json.Unmarshal(data, &loadedPlan); err == nil {
				p = loadedPlan
				e.mu.Lock()
				e.cachedPlan[runID] = p
				e.mu.Unlock()
			}
		}
	}
	if p.ID == "" && e.planReader != nil && run.PlanID != "" {
		if loadedPlan, err := e.planReader.GetPlan(ctx, run.PlanID, run.PlanVersion); err == nil {
			p = loadedPlan
			e.mu.Lock()
			e.cachedPlan[runID] = p
			e.mu.Unlock()
		}
	}

	if g.DesiredOutcome == "" && runDir != "" {
		if data, err := os.ReadFile(filepath.Join(runDir, runID+"_goal.json")); err == nil {
			var loadedGoal model.GoalContract
			if err := json.Unmarshal(data, &loadedGoal); err == nil {
				g = loadedGoal
				e.mu.Lock()
				e.cachedGoal[runID] = g
				e.mu.Unlock()
			}
		}
	}
	if g.DesiredOutcome == "" && e.goalReader != nil {
		targetID := run.SessionID
		if targetID != "" {
			if loadedGoal, err := e.goalReader.GetActiveGoalContract(ctx, targetID); err == nil && loadedGoal.DesiredOutcome != "" {
				g = loadedGoal
			}
		}
		if g.DesiredOutcome == "" && run.GoalID != "" {
			if loadedGoal2, err2 := e.goalReader.GetActiveGoalContract(ctx, run.GoalID); err2 == nil && loadedGoal2.DesiredOutcome != "" {
				g = loadedGoal2
			}
		}
		if g.DesiredOutcome != "" {
			e.mu.Lock()
			e.cachedGoal[runID] = g
			e.mu.Unlock()
		}
	}

	// Main Execution Loop
	for {
		select {
		case <-ctx.Done():
			run.State = RunPaused
			if err := e.persistRun(ctx, &run); err != nil {
				return &run, err
			}
			return &run, ctx.Err()
		default:
		}

		// Re-fetch current run state
		currentRun, err := e.store.GetRun(ctx, runID)
		if err != nil {
			return nil, err
		}
		run = currentRun

		if err := e.ValidateRunGoal(ctx, run); err != nil {
			return &run, err
		}
		if run.State != RunRunning {
			return &run, nil
		}
		if selectedTask != "" && run.Tasks[selectedTask].State == TaskCompletedPendingVerify {
			allComplete := true
			for id, task := range run.Tasks {
				if task.State != TaskCompletedPendingVerify && run.RetainedMerges[id] == "" {
					allComplete = false
					break
				}
			}
			if !allComplete {
				run.State = RunPaused
				run.CurrentPhase = PhasePaused
				run.SelectedTask = ""
				if err := e.persistRun(ctx, &run); err != nil {
					return &run, err
				}
				return &run, nil
			}
		}

		// 1. Identify ready tasks via scheduler
		schedTasks, err := e.scheduler.nextSchedulableTasks(&run, time.Now().UTC(), selectedTask)
		if err != nil {
			return &run, err
		}
		if len(schedTasks) == 0 {
			// Check if all tasks are complete
			allComplete := true
			hasFailure := false
			for _, t := range run.Tasks {
				if t.State == TaskFailed {
					hasFailure = true
					break
				}
				if t.State != TaskCompletedPendingVerify && run.RetainedMerges[t.TaskID] == "" {
					allComplete = false
				}
			}

			if hasFailure {
				run.State = RunFailed
				run.CurrentPhase = PhaseTerminated
				if err := e.persistRun(ctx, &run); err != nil {
					return &run, err
				}
				return &run, runFailedError(run)
			}

			if allComplete {
				return &run, e.completePendingVerification(ctx, &run)
			}

			// Some tasks blocked or needing approval
			return &run, nil
		}

		// 2. Execute ready tasks
		progressMade := false
		for _, candidate := range schedTasks {
			taskID := candidate.TaskID
			t := run.Tasks[taskID]

			// Runtime-owned dispatch admission precedes any task execution effects.
			// Keep the exact checked instance even if registration changes later.
			admittedHarness, guarded, admissionErr := e.admitWorkerHarness(t.AssignedHarness)
			if admissionErr != nil {
				return &run, e.refuseWorkerHarness(ctx, &run, t, admissionErr)
			}

			// Check Approval requirement
			if t.ApprovalRequired && t.ApprovalID == "" {
				appReq := ApprovalRequest{
					RunID:          run.RunID,
					TaskID:         t.TaskID,
					PlanID:         run.PlanID,
					PlanVersion:    run.PlanVersion,
					Attempt:        t.Attempts + 1,
					OperationType:  "TASK_EXECUTE",
					TargetResource: filepath.Join(t.TargetFiles...),
					RiskLevel:      model.R2,
					Scope:          "task_mutation",
					Authority:      defaultTaskApprovalAuthority(),
					Parameters:     t.Description,
				}
				app, err := e.approvals.RequestApproval(appReq)
				if err != nil {
					return &run, err
				}
				t.ApprovalID = app.ApprovalID
				// Extreme only: an exact approved-plan task scope is granted by
				// the runtime and executes in this same round.
				if e.grantApprovedPlanTask(ctx, run, t, *app) {
					t.State = TaskReady
					run.Tasks[taskID] = t
					if err := e.persistRun(ctx, &run); err != nil {
						return &run, err
					}
				} else {
					t.State = TaskNeedsApproval
					run.Tasks[taskID] = t
					run.State = RunNeedsApproval
					run.CurrentPhase = PhaseAwaitingApproval
					if err := e.persistRun(ctx, &run); err != nil {
						return &run, err
					}

					_, _ = e.journal.Append(JournalEvent{
						RunID:     run.RunID,
						TaskID:    t.TaskID,
						Actor:     "MARSHAL_ENGINE",
						EventType: "APPROVAL_REQUESTED",
						Summary:   fmt.Sprintf("Approval requested for task %s", t.TaskID),
					})
					return &run, nil
				}
			}

			// If task needs approval and not approved yet, skip for now
			if t.State == TaskNeedsApproval {
				app, err := e.approvals.GetApproval(t.ApprovalID)
				if err != nil || app.Status != ApprovalApproved {
					continue
				}
				// Approval granted!
				t.State = TaskReady
				run.Tasks[taskID] = t
			}

			// Acquire lease for mutating tasks
			var lease *Lease
			if t.Mutates {
				agentID := t.AssignedRole
				if agentID == "" {
					agentID = t.AssignedHarness
				}
				if agentID == "" {
					agentID = "worker-" + t.TaskID
				}
				if t.NativeTurn != nil && t.LeaseID != "" {
					// A paused live provider turn retains its exact mutation lease;
					// reacquiring would either conflict with itself or silently steal
					// ownership after a restart. Verify and renew only that lease.
					if err := e.leases.VerifyOwner(t.TaskID, agentID, t.LeaseID, nowUTC()); err != nil {
						return &run, fmt.Errorf("%w: native provider lease cannot be resumed: %v", ErrLeaseExpired, err)
					}
					if err := e.leases.RenewLease(t.LeaseID, agentID, e.workerLeaseTTL(), nowUTC()); err != nil {
						return &run, fmt.Errorf("%w: native provider lease renewal failed: %v", ErrLeaseExpired, err)
					}
					lease = &Lease{LeaseID: t.LeaseID, AgentID: agentID}
				} else {
					l, err := e.leases.AcquireLease(AcquireLeaseRequest{
						RunID:           run.RunID,
						TaskID:          t.TaskID,
						AgentID:         agentID,
						Role:            agentID,
						ScopedResources: t.TargetFiles,
						MutationScope:   "mutate",
						TTL:             e.workerLeaseTTL(),
						Now:             nowUTC(),
					})
					if err != nil {
						if errors.Is(err, ErrLeaseConflict) {
							// Lease conflict: another worker is mutating overlapping resources; wait
							continue
						}
						return &run, fmt.Errorf("failed to acquire lease for task %s: %w", t.TaskID, err)
					}
					lease = l
					t.LeaseID = l.LeaseID
				}
			}

			// Checkpoints: capture checkpoint before task if designated
			if len(t.CheckpointsBefore) > 0 {
				cp, err := e.checkpoints.CaptureCheckpoint(ctx, run.RunID, t.TaskID, "Pre-task checkpoint")
				if err == nil {
					run.Checkpoints = append(run.Checkpoints, cp)
				}
			}

			// Prepare worktree
			wtPath, err := e.prepareTaskWorktree(ctx, run, t)
			if err != nil {
				if t.Mutates && lease != nil {
					_ = e.leases.ReleaseLease(lease.LeaseID, lease.AgentID, nowUTC())
				}
				return &run, fmt.Errorf("failed to prepare worktree: %w", err)
			}
			t.WorktreePath = wtPath
			if run.Delivery == DeliveryPreserveBranch && t.BaseCommit == "" {
				t.BaseCommit = run.BaseCommit
			}

			// Synthesize constraint package
			pkg, err := BuildConstraintPackage(g, t, p)
			if err != nil {
				if run.Delivery != DeliveryPreserveBranch {
					e.cleanWorktreeUnlessPaused(ctx, run.RunID, wtPath)
				}
				if t.Mutates && lease != nil {
					_ = e.leases.ReleaseLease(lease.LeaseID, lease.AgentID, nowUTC())
				}
				return &run, err
			}

			if err := e.reserveTaskLaneAttempt(ctx, run, t); err != nil {
				if lease != nil {
					_ = e.leases.ReleaseLease(lease.LeaseID, lease.AgentID, nowUTC())
				}
				// A parent pause during worktree preparation stops this turn
				// before reservation. Return the durable pause just as the
				// scheduling loop would, so the same attempt can resume.
				if errors.Is(err, errTaskLaneParentPaused) {
					if current, getErr := e.store.GetRun(ctx, runID); getErr == nil && current.State == RunPaused {
						return &current, nil
					}
				}
				return &run, err
			}

			// Transition task to running
			t.State = TaskRunning
			t.Attempts++
			t.ManualAttemptID = manualTaskAttempt(ctx)
			now := time.Now().UTC()
			t.StartedAt = &now
			// Persist the revision the harness will receive. A store snapshot
			// must not depend on a later mutation of the executor's task map.
			t.RunRevision = run.Version + 1
			run.Tasks[taskID] = t
			if err := e.persistRun(ctx, &run); err != nil {
				if lease != nil && t.NativeTurn == nil {
					_ = e.leases.ReleaseLease(lease.LeaseID, lease.AgentID, nowUTC())
				}
				// A pause or cancel recorded while this round prepared the
				// task wins: nothing started, so the run stops as the loop
				// would have stopped on the next round.
				if errors.Is(err, ErrRunConflict) {
					if current, getErr := e.store.GetRun(ctx, runID); getErr == nil && current.State != RunRunning && current.Tasks[taskID].State != TaskRunning {
						return &current, nil
					}
				}
				return &run, err
			}

			// Execute using assigned harness
			harnessName := t.AssignedHarness
			if harnessName == "" {
				harnessName = "unbound"
			}
			harness, harnessErr := admittedHarness, error(nil)
			if !guarded {
				harness, harnessErr = e.GetHarness(harnessName)
			}
			result := TaskResult{TaskID: t.TaskID}
			execErr := harnessErr
			if harnessErr == nil {
				noteWorkerStart(ctx, t)
				result, execErr = e.dispatchTask(ctx, run, t, pkg, wtPath, harness)
			}
			// Cancellation is a durable canonical transition. A worker can return
			// concurrently after its typed provider interrupt has been accepted;
			// never let that late result overwrite CANCELLED with a failure or a
			// synthetic success.
			if latest, latestErr := e.store.GetRun(ctx, runID); latestErr != nil {
				return &run, latestErr
			} else if latest.State == RunCancelled || latest.State == RunCancelling {
				captureErr := e.retainCancelledTaskResult(&latest, taskID, result)
				if err := e.persistRun(context.WithoutCancel(ctx), &latest); err != nil {
					return &latest, err
				}
				if captureErr != nil {
					return &latest, captureErr
				}
				e.settleCancelledTaskLane(latest, t, lease)
				return &latest, nil
			} else {
				// A native provider can bind its accepted thread/turn while WaitTurn
				// is still in progress. Refresh the local run before projecting the
				// terminal result so the later write preserves that durable binding
				// (and uses the store's current CAS revision).
				run = latest
				var exists bool
				t, exists = run.Tasks[taskID]
				if !exists {
					return &run, fmt.Errorf("%w: task %s disappeared during native execution", ErrRunInvalid, taskID)
				}
			}
			if result.NativeTurn != nil {
				if err := validateNativeTurnBinding(*result.NativeTurn, run, t, wtPath); err != nil {
					// Preserve the provider's original refusal (for example a
					// worktree digest mismatch) instead of masking it as a less
					// actionable binding error. A successful provider result still
					// cannot pass this validation.
					if execErr == nil {
						execErr = err
					}
				} else {
					binding := *result.NativeTurn
					t.NativeTurn = &binding
				}
			}

			// Record Budget Consumption
			if execErr == nil && e.ownsProviderTransportAdmission(result, run, t) {
				if err := e.releaseProviderTransportReservation(ctx, result, run, t); err != nil {
					return &run, err
				}
			} else {
				run.BudgetConsumed.ModelCalls++
			}
			if t.Attempts > 1 {
				run.BudgetConsumed.Retries++
			}
			run.BudgetConsumed.Handoffs = len(run.Handoffs)
			run.BudgetConsumed.InputTokens += result.InputTokens
			run.BudgetConsumed.OutputTokens += result.OutputTokens

			// Stop can win even when the harness returns success or its own error.
			// Keep any durable native turn bound for its normal recovery.
			cancelErr := ctx.Err()
			manualInterrupted := cancelErr != nil && t.ManualAttemptID != "" && t.NativeTurn == nil && result.NativeTurn == nil
			if manualInterrupted && !errors.Is(execErr, cancelErr) {
				execErr = errors.Join(cancelErr, execErr)
			}

			e.operationMu.Lock()
			stoppedTurn := e.stoppingTurns[runID] || run.StoppedByOperator && run.State == RunPaused
			delete(e.stoppingTurns, runID)
			e.operationMu.Unlock()

			// A governed provider may discover a native approval requirement only
			// after the task has begun (for example, an app-server tool request).
			// It is still a Process 05 pause, not a worker failure and never an
			// adapter-local "accept" decision. Persist the exact durable approval,
			// release this execution attempt, and let DecideApproval re-admit the
			// task through the normal scheduler.
			providerApprovalPaused := false
			if stoppedTurn && !result.NeedsApproval && (execErr != nil || !result.Success || run.Delivery != DeliveryPreserveBranch) {
				t.State = TaskPending
				t.StartedAt = nil
				t.LeaseID = ""
				if run.Delivery == DeliveryPreserveBranch && t.CanonicalTaskID != "" {
					// A fresh admission keeps the interrupted attempt's
					// branch and dirty worktree available for inspection.
					t.InterruptedAttempt = t.Attempts
				}
			} else if result.NeedsApproval && !manualInterrupted {
				if execErr != nil || result.ApprovalReq == nil {
					t.State = TaskFailed
					t.LastFailureReason = "worker reported an invalid native approval pause"
				} else if result.NativeApprovalID != "" {
					// A typed provider bridge has already placed the exact request
					// in the canonical queue. Never create a second, generic record:
					// doing so would make one operator decision ambiguously authorize
					// two native requests.
					app, approvalErr := e.approvals.GetApproval(result.NativeApprovalID)
					if approvalErr != nil || app.RunID != run.RunID || app.TaskID != t.TaskID || app.OperationType == "" || app.Status != ApprovalRequested {
						t.State = TaskFailed
						t.LastFailureReason = "worker referenced an invalid native approval record"
					} else {
						t.ApprovalID = app.ApprovalID
						t.ApprovalRequired = true
						t.State = TaskNeedsApproval
						run.State = RunNeedsApproval
						run.CurrentPhase = PhaseAwaitingApproval
						providerApprovalPaused = true
					}
				} else {
					req := *result.ApprovalReq
					req.RunID = run.RunID
					req.TaskID = t.TaskID
					req.PlanID = run.PlanID
					req.PlanVersion = run.PlanVersion
					if req.OperationType == "" || req.TargetResource == "" || req.Scope == "" || req.CurrentState == "" {
						t.State = TaskFailed
						t.LastFailureReason = "worker reported an incomplete native approval binding"
					} else if app, approvalErr := e.approvals.RequestApproval(req); approvalErr != nil {
						t.State = TaskFailed
						t.LastFailureReason = fmt.Sprintf("native approval request failed: %v", approvalErr)
					} else {
						original := t.ApprovalID
						t.ApprovalID = app.ApprovalID
						t.ApprovalRequired = true
						_, _ = e.journal.Append(JournalEvent{
							RunID: run.RunID, TaskID: t.TaskID, Actor: harnessName,
							EventType: "PROVIDER_APPROVAL_REQUESTED",
							Summary:   fmt.Sprintf("Provider-native approval requested for task %s", t.TaskID),
						})
						// Extreme only: the brokered transport of an approved-plan
						// task is granted by the runtime. The task is re-admitted
						// in this same round through the ordinary resume path.
						if e.grantApprovedPlanTransport(ctx, run, t, original, *app) {
							t.State = TaskReady
						} else {
							t.State = TaskNeedsApproval
							run.State = RunNeedsApproval
							run.CurrentPhase = PhaseAwaitingApproval
							providerApprovalPaused = true
						}
					}
				}
			} else if execErr != nil || !result.Success {
				failReason := "worker execution error"
				if execErr != nil {
					failReason = cancellationReason(ctx, execErr)
				} else if result.ErrorMessage != "" {
					failReason = result.ErrorMessage
				}
				t.State = TaskFailed
				t.LastFailureReason = failReason
				if !manualInterrupted && e.captureFailedDiagnostics(&run, &t, result.EvidenceList) != nil {
					// Keep the original failure and refuse the entire diagnostic
					// batch; neither raw output nor validation details are events.
					t.LastFailureReason += "; failed diagnostic capture refused"
				}
				var interruption model.WorkerInterruption
				if ctx.Err() == nil {
					errors.As(execErr, &interruption)
				}
				run.Failures = append(run.Failures, RunFailure{
					TaskID:        t.TaskID,
					Stage:         "EXECUTE",
					Reason:        t.LastFailureReason,
					Timestamp:     time.Now().UTC(),
					Recoverable:   manualInterrupted,
					ProviderLimit: result.ProviderLimit,
					Interruption:  interruption,
				})
			} else {
				// Alignment check of the task's changes against its goal,
				// taken before the worktree is committed or reconciled.
				e.mu.RLock()
				goal, haveGoal := e.cachedGoal[run.RunID]
				e.mu.RUnlock()
				if haveGoal {
					t.Alignment = checkAlignment(ctx, goal, run, t, wtPath)
				}
				// Success: reconcile changes to project root
				if run.Delivery == DeliveryPreserveBranch {
					// The worker finished: a stop that comes now must not turn
					// its work into a failure halfway through recording it.
					recordCtx, recorded := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
					commit, err := commitTaskWorktree(recordCtx, wtPath, t.TaskID, t.Description)
					recorded()
					if err != nil {
						t.State = TaskFailed
						t.LastFailureReason = err.Error()
						run.Failures = append(run.Failures, handInFailure(t.TaskID, t.LastFailureReason))
					} else {
						t.ResultCommit = commit
					}
				} else if t.Mutates {
					modifiedFiles, err := e.worktrees.ReconcileChanges(wtPath, t.TargetFiles)
					if err != nil {
						t.State = TaskFailed
						t.LastFailureReason = err.Error()
						run.Failures = append(run.Failures, handInFailure(t.TaskID, t.LastFailureReason))
					} else {
						// Invalidate stale evidence for modified files
						e.oracle.InvalidateByFiles(run.RunID, modifiedFiles, fmt.Sprintf("Task %s mutation", t.TaskID), time.Now().UTC())
					}
				}

				if t.State != TaskFailed {
					// Record collected evidence
					var captureErr error
					for _, ev := range result.EvidenceList {
						if hasFailedDiagnosticIdentity(run, ev.EvidenceID) {
							captureErr = errors.Join(captureErr, fmt.Errorf("%w: failed diagnostic identity cannot support completion", ErrRunInvalid))
							continue
						}
						ev.RunID = run.RunID
						recordedEv, err := e.oracle.RecordEvidence(ev)
						if err != nil {
							captureErr = errors.Join(captureErr, err)
						} else {
							t.CollectedEvidence = append(t.CollectedEvidence, recordedEv.EvidenceID)
							run.Evidence = append(run.Evidence, EvidenceRef{
								EvidenceID:          recordedEv.EvidenceID,
								ProviderObservation: cloneProviderObservation(recordedEv.ProviderObservation),
								TaskID:              t.TaskID,
								Type:                "tool_output",
								Digest:              recordedEv.OutputDigest,
								Status:              recordedEv.Status,
								CapturedAt:          recordedEv.CreatedAt,
							})
						}
					}

					// Record claims
					for _, cl := range result.Claims {
						cl.RunID = run.RunID
						if _, err := e.oracle.RecordClaim(cl); err != nil {
							captureErr = errors.Join(captureErr, err)
						}
					}

					run.EvidenceRecords = e.oracle.ListEvidenceForRun(run.RunID)
					run.ClaimRecords = e.oracle.ListClaimsForRun(run.RunID)
					compTime := time.Now().UTC()
					t.CompletedAt = &compTime
					t.State = TaskCompletedPendingVerify
					if captureErr != nil {
						t.State = TaskFailed
						t.CompletedAt = nil
						t.LastFailureReason = "incomplete evidence: " + captureErr.Error()
					}
				}
			}

			actor := harnessName
			if harness != nil {
				actor = harness.Name()
			}
			_, journalErr := e.journal.Append(JournalEvent{
				RunID:       run.RunID,
				TaskID:      t.TaskID,
				Actor:       actor,
				EventType:   "TASK_FINISHED",
				StateBefore: string(TaskRunning),
				StateAfter:  string(t.State),
				Summary:     fmt.Sprintf("Task %s completed with state %s", t.TaskID, t.State),
			})
			if journalErr != nil {
				t.State = TaskFailed
				t.CompletedAt = nil
				t.LastFailureReason = "incomplete evidence: journal: " + journalErr.Error()
			}

			// A live native provider turn owns its worktree and lease until the
			// exact queued approval is resolved. Cleaning or releasing either
			// here would permit a conflicting worker to change the target while
			// Codex is paused. Terminal/failure paths retain the old cleanup.
			// Only a live app-server turn retains its resources. Other native
			// provider approvals are restartable scheduler pauses and must release
			// their lease before re-admission.
			retainLiveNativeTurn := providerApprovalPaused && t.NativeTurn != nil
			if !retainLiveNativeTurn {
				if !stoppedTurn && run.State != RunPaused && run.Delivery != DeliveryPreserveBranch && !strings.HasPrefix(t.LastFailureReason, "incomplete evidence:") {
					e.cleanWorktreeUnlessPaused(ctx, run.RunID, wtPath)
				}
				if t.Mutates && lease != nil {
					_ = e.leases.ReleaseLease(lease.LeaseID, lease.AgentID, nowUTC())
				}
			}

			if providerApprovalPaused && result.NativeApprovalID != "" && t.NativeTurn != nil {
				// persistRun increments the canonical run revision. Bind the live
				// provider turn to that post-persist revision so approval-time CAS
				// can detect any intervening state change.
				t.NativeTurn.RunRevision = run.Version + 1
			}
			run.Tasks[taskID] = t
			if err := e.persistRun(ctx, &run); err != nil {
				return &run, err
			}

			// Admission stops at the first provider-native approval pause. In
			// particular, another ready task must not race past a newly raised
			// hard gate in this same scheduler pass.
			if providerApprovalPaused {
				return &run, nil
			}

			progressMade = true
		}

		if !progressMade {
			break
		}
	}

	return &run, nil
}

func validateNativeTurnBinding(binding NativeTurnBinding, run ExecutionRun, task TaskExecution, worktree string) error {
	if binding.Provider == "" || binding.ThreadID == "" || binding.TurnID == "" || binding.Worktree == "" || binding.Worktree != worktree || binding.ConstraintDigest == "" || binding.RunRevision <= 0 {
		return fmt.Errorf("%w: incomplete or mismatched native provider turn binding", ErrRunInvalid)
	}
	if task.RunID != run.RunID || binding.RunRevision != task.RunRevision {
		return fmt.Errorf("%w: native provider turn is stale for Process 05 run (binding revision %d, task revision %d)", ErrRunInvalid, binding.RunRevision, task.RunRevision)
	}
	return nil
}

// interruptTurnLocked ends an active turn after dispatch has been fenced.
// The executor keeps the worktree and leaves the task resumable.
func (e *Engine) interruptTurnLocked(runID string) {
	if _, active := e.activeRuns[runID]; active {
		if e.stoppingTurns == nil {
			e.stoppingTurns = make(map[string]bool)
		}
		e.stoppingTurns[runID] = true
		if cancel := e.turnCancels[runID]; cancel != nil {
			cancel()
		}
	}
}

// Serialize cleanup with Stop so a turn settling at the same time cannot
// remove a stopped run's worktree after the pause takes effect.
func (e *Engine) cleanWorktreeUnlessPaused(ctx context.Context, runID, path string) {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	if run, err := e.store.GetRun(ctx, runID); err == nil && run.State == RunRunning {
		_ = e.worktrees.CleanWorktree(ctx, path)
	}
}

// persistRun keeps the caller's in-memory CAS revision aligned with the
// canonical store. Ignoring UpdateRun errors previously let a later stale copy
// overwrite (or merely pretend to overwrite) a provider pause, which is
// particularly unsafe for durable native turns.
func (e *Engine) persistRun(ctx context.Context, run *ExecutionRun) error {
	if run == nil {
		return fmt.Errorf("%w: cannot persist nil run", ErrRunInvalid)
	}
	if handled, err := e.persistTaskLaneRun(ctx, run); handled {
		return err
	}
	if err := e.store.UpdateRun(ctx, *run); err != nil {
		return err
	}
	run.Version++
	run.UpdatedAt = time.Now().UTC()
	return nil
}

// completePendingVerification ends a running run whose every task completed:
// it is done pending verification with no task selected. The execution loop
// ends a run this way, and so does a resume of a run whose work finished
// while it was paused (run_control.go).
func (e *Engine) completePendingVerification(ctx context.Context, run *ExecutionRun) error {
	if run.State != RunRunning {
		return fmt.Errorf("%w: cannot complete run from state %s", ErrInvalidStateTransition, run.State)
	}
	run.State = RunDonePendingVerification
	run.CurrentPhase = PhaseCompletedPending
	run.SelectedTask = ""
	now := time.Now().UTC()
	run.EndedAt = &now
	if err := e.persistRun(ctx, run); err != nil {
		return err
	}
	_, _ = e.journal.Append(JournalEvent{
		RunID:       run.RunID,
		Timestamp:   now,
		Actor:       "MARSHAL_ENGINE",
		EventType:   "RUN_COMPLETED_PENDING_VERIFY",
		StateBefore: string(RunRunning),
		StateAfter:  string(RunDonePendingVerification),
		Summary:     "All tasks completed pending verification",
	})
	return nil
}

// DecideApproval handles a human decision on a pending approval.
func (e *Engine) DecideApproval(ctx context.Context, approvalID string, approve bool, decider, reason string) error {
	now := time.Now().UTC()
	// Verify the owning run before mutating the approval record. Otherwise an
	// orphaned provider approval could be marked APPROVED even though no
	// Process 05 task exists to consume it.
	pending, err := e.approvals.GetApproval(approvalID)
	if err != nil {
		return err
	}
	// A live native provider approval belongs to the still-running provider
	// turn. It must be consumed by its typed adapter bridge, which verifies the
	// native session/turn/tool binding immediately before replying to the
	// provider. Treating it as an ordinary task approval here would incorrectly
	// put the task back in READY while that provider turn is still live.
	if IsNativeProviderApproval(pending.OperationType) {
		return fmt.Errorf("%w: native %s approval requires its bound provider bridge", ErrRunBlocked, pending.OperationType)
	}
	run, err := e.store.GetRun(ctx, pending.RunID)
	if err != nil {
		return err
	}
	if approve {
		if err := e.ValidateRunGoal(ctx, run); err != nil {
			return err
		}
	}
	app, err := e.approvals.DecideContext(ctx, approvalID, approve, decider, reason, now)
	if err != nil {
		return err
	}

	if t, exists := run.Tasks[app.TaskID]; exists {
		if approve {
			t.State = TaskReady
		} else {
			t.State = TaskBlocked
			t.LastFailureReason = fmt.Sprintf("Approval denied by %s: %s", decider, reason)
		}
		run.Tasks[app.TaskID] = t
	}

	if run.State == RunNeedsApproval && approve {
		run.State = RunRunning
		run.CurrentPhase = PhaseExecuting
	}
	privateTaskLaneApprovalReady(&run, approve)

	if err := e.persistRun(ctx, &run); err != nil {
		return err
	}

	_, _ = e.journal.Append(JournalEvent{
		RunID:     app.RunID,
		TaskID:    app.TaskID,
		Actor:     decider,
		EventType: "APPROVAL_DECIDED",
		Summary:   fmt.Sprintf("Approval %s decided: approved=%v (%s)", approvalID, approve, reason),
	})

	return nil
}

// grantOpenPlanTask grants the open request of a waiting task when the approved
// plan covers exactly that task, and makes the task ready.
func (e *Engine) grantOpenPlanTask(ctx context.Context, run *ExecutionRun, task *TaskExecution) bool {
	if task.ApprovalID == "" || run.State != RunNeedsApproval && run.State != RunRunning {
		return false
	}
	approval, err := e.approvals.GetApproval(task.ApprovalID)
	if err != nil {
		return false
	}
	resumed := *run
	resumed.State, resumed.CurrentPhase = RunRunning, PhaseExecuting
	if !e.grantApprovedPlanTask(ctx, resumed, *task, *approval) {
		return false
	}
	task.State = TaskReady
	*run = resumed
	run.Tasks[task.TaskID] = *task
	return true
}

// ClearExpiredTaskApproval clears an expired unanswered TASK_EXECUTE approval
// binding on explicit owner retry so the next dispatch requests a fresh ticket
// through normal authority. An old grant, denial, live approval, or non-task
// approval is never cleared or renewed here.
func (e *Engine) ClearExpiredTaskApproval(ctx context.Context, runID, taskID string, now time.Time) (*RuntimeApproval, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	t, exists := run.Tasks[taskID]
	if !exists {
		return nil, fmt.Errorf("%w: task %s not found in run %s", ErrRunInvalid, taskID, runID)
	}
	if t.State != TaskNeedsApproval || t.ApprovalID == "" || !t.ApprovalRequired {
		return nil, fmt.Errorf("%w: task %s has no pending approval wait to clear", ErrInvalidStateTransition, taskID)
	}
	app, err := e.approvals.GetApproval(t.ApprovalID)
	if err != nil {
		return nil, err
	}
	if app.OperationType != "TASK_EXECUTE" || app.RunID != run.RunID || app.TaskID != taskID || app.PlanID != run.PlanID || app.PlanVersion != run.PlanVersion {
		return nil, fmt.Errorf("%w: approval binding does not match task %s", ErrRunConflict, taskID)
	}
	if app.ApprovedBy != "" || app.HardViolation {
		return nil, fmt.Errorf("%w: decided or hard-violation approval cannot be cleared as expired", ErrInvalidStateTransition)
	}
	if app.Status == ApprovalRequested {
		if app.ExpiresAt == nil || now.Before(*app.ExpiresAt) {
			return nil, fmt.Errorf("%w: approval %s is not expired", ErrInvalidStateTransition, app.ApprovalID)
		}
		expired, _, expErr := e.approvals.Expire(app.ApprovalID, now)
		if expErr != nil {
			return nil, expErr
		}
		if expired == nil {
			return nil, fmt.Errorf("%w: approval %s disappeared before expiry", ErrInvalidStateTransition, app.ApprovalID)
		}
		if expired.Status != ApprovalExpired {
			return expired, fmt.Errorf("%w: approval %s transitioned to %s before expiry", ErrInvalidStateTransition, app.ApprovalID, expired.Status)
		}
		app = expired
	} else if app.Status != ApprovalExpired {
		return app, fmt.Errorf("%w: approval %s is %s, not EXPIRED", ErrInvalidStateTransition, app.ApprovalID, app.Status)
	}
	t.ApprovalID = ""
	t.State = TaskPending
	t.UpdatedAt = now
	run.Tasks[taskID] = t
	if run.State == RunNeedsApproval {
		run.State = RunPaused
		run.CurrentPhase = PhasePaused
	}
	run.UpdatedAt = now
	if err := e.persistRun(ctx, &run); err != nil {
		return nil, err
	}
	_, _ = e.journal.Append(JournalEvent{
		RunID:       run.RunID,
		TaskID:      taskID,
		Timestamp:   now,
		Actor:       "MARSHAL_ENGINE",
		EventType:   "APPROVAL_EXPIRED_CLEARED",
		StateBefore: string(TaskNeedsApproval),
		StateAfter:  string(TaskPending),
		Summary:     fmt.Sprintf("Expired TASK_EXECUTE approval %s cleared on owner retry for fresh approval", app.ApprovalID),
	})
	return app, nil
}

// SetRunContext explicitly sets the cached goal and plan for a run (e.g. after crash recovery).
func (e *Engine) SetRunContext(runID string, goal model.GoalContract, p plan.ExecutionPlan) {
	if reader, ok := e.goalReader.(*MemoryGoalReader); ok {
		reader.AddGoal(goal)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cachedGoal[runID] = goal
	e.cachedPlan[runID] = p
}

// AssembleProcess06Bundle compiles the final handoff bundle for Process 06 verification.
func (e *Engine) AssembleProcess06Bundle(ctx context.Context, runID string) (*Process06HandoffBundle, error) {
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}

	if run.State != RunDonePendingVerification {
		return nil, fmt.Errorf("%w: cannot assemble Process 06 handoff bundle: run %s is in state %s, expected %s", ErrRunInvalid, runID, run.State, RunDonePendingVerification)
	}

	for _, t := range run.Tasks {
		if t.State != TaskCompletedPendingVerify {
			return nil, fmt.Errorf("%w: cannot assemble Process 06 handoff bundle: task %s in incomplete state %s", ErrRunInvalid, t.TaskID, t.State)
		}
	}

	// A new CLI process has no engine caches. Read the exact durable plan,
	// with the persisted initialization snapshot as the standalone fallback.
	var p plan.ExecutionPlan
	if e.planReader != nil {
		p, err = e.planReader.GetPlan(ctx, run.PlanID, run.PlanVersion)
		if err != nil {
			p = plan.ExecutionPlan{}
		}
	}
	if p.ID == "" {
		raw, readErr := os.ReadFile(filepath.Join(e.cfg.ProjectRoot, statepath.DirName, "runs", runID+"_plan.json"))
		if readErr != nil {
			return nil, fmt.Errorf("%w: durable handoff plan unavailable: %v", ErrEvidenceMissing, readErr)
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, fmt.Errorf("%w: durable handoff plan malformed", ErrRunInvalid)
		}
	}
	if p.ID != run.PlanID || p.Version != run.PlanVersion || p.ProjectID != run.ProjectID || p.Goal.GoalID != run.GoalID || p.Goal.Revision != run.GoalRevision {
		return nil, fmt.Errorf("%w: durable handoff plan binding differs", ErrRunInvalid)
	}
	tasksList := make([]TaskExecution, 0, len(run.Tasks))
	for _, t := range run.Tasks {
		tasksList = append(tasksList, t)
	}
	sort.Slice(tasksList, func(i, j int) bool { return tasksList[i].TaskID < tasksList[j].TaskID })
	evidenceBundle := run.EvidenceRecords
	claims := run.ClaimRecords
	records := make(map[string]ExecutionEvidence, len(evidenceBundle))
	for _, ev := range evidenceBundle {
		if ev.EvidenceID == "" || ev.RunID != runID {
			return nil, fmt.Errorf("%w: foreign handoff evidence", ErrRunInvalid)
		}
		if _, duplicate := records[ev.EvidenceID]; duplicate {
			return nil, fmt.Errorf("%w: duplicate handoff evidence", ErrRunInvalid)
		}
		records[ev.EvidenceID] = ev
	}
	for _, ref := range run.Evidence {
		ev, ok := records[ref.EvidenceID]
		if !ok || ev.OutputDigest != ref.Digest {
			return nil, fmt.Errorf("%w: durable evidence %s unavailable or changed", ErrEvidenceMissing, ref.EvidenceID)
		}
	}
	for _, task := range tasksList {
		for _, id := range task.CollectedEvidence {
			if _, ok := records[id]; !ok {
				return nil, fmt.Errorf("%w: durable task evidence %s unavailable", ErrEvidenceMissing, id)
			}
		}
	}
	for _, claim := range claims {
		if claim.RunID != runID {
			return nil, fmt.Errorf("%w: foreign handoff claim", ErrRunInvalid)
		}
		for _, id := range claim.EvidenceRefs {
			if _, ok := records[id]; !ok {
				return nil, fmt.Errorf("%w: durable claim evidence %s unavailable", ErrEvidenceMissing, id)
			}
		}
	}
	// Bind the handoff to the exact committed tree. An empty or guessed tree
	// would let Process 06 certify a different checkout than Process 05 ran.
	finalGitTree, err := WorkspaceTreeDigestContext(ctx, e.cfg.ProjectRoot)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve final workspace tree for Process 06: %v", ErrIsolationCompromised, err)
	}

	bundle := &Process06HandoffBundle{
		ProjectID:               run.ProjectID,
		GoalID:                  run.GoalID,
		GoalRevision:            run.GoalRevision,
		PlanID:                  run.PlanID,
		PlanVersion:             run.PlanVersion,
		RunID:                   run.RunID,
		RunVersion:              run.Version,
		FinalState:              run.State,
		FinalGitTree:            finalGitTree,
		Tasks:                   tasksList,
		Claims:                  claims,
		EvidenceBundle:          evidenceBundle,
		Checkpoints:             run.Checkpoints,
		BudgetConsumed:          run.BudgetConsumed,
		VerificationObligations: p.Verification,
		CompletedAt:             time.Now().UTC(),
	}

	return bundle, nil
}

// GetRun retrieves an owned snapshot under the engine's admission lock.
// The store also copies mutable state under its lock: callers must never
// receive maps that a running executor or native continuation can mutate.
func (e *Engine) GetRun(ctx context.Context, runID string) (ExecutionRun, error) {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	return e.store.GetRun(ctx, runID)
}

// ListRuns retrieves all runs from the store.
func (e *Engine) ListRuns(ctx context.Context) ([]ExecutionRun, error) {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	return e.store.ListRuns(ctx)
}

// RollbackToCheckpoint restores the workspace to a prior checkpoint.
func (e *Engine) RollbackToCheckpoint(ctx context.Context, checkpointID string) (CheckpointRecord, error) {
	if e.checkpoints == nil {
		return CheckpointRecord{}, fmt.Errorf("%w: checkpoint engine unavailable", ErrCheckpointFailed)
	}
	record, err := e.checkpoints.GetCheckpoint(checkpointID)
	if err != nil {
		return CheckpointRecord{}, err
	}

	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	if _, running := e.activeRuns[record.RunID]; running {
		return CheckpointRecord{}, fmt.Errorf("%w: run %s is actively executing", ErrCheckpointFailed, record.RunID)
	}
	if record.RunID != "" {
		run, runErr := e.store.GetRun(ctx, record.RunID)
		if runErr != nil {
			return CheckpointRecord{}, fmt.Errorf("%w: cannot verify checkpoint run state: %v", ErrCheckpointFailed, runErr)
		}
		if len(run.ActiveWorkers) > 0 || run.State == RunRunning || run.State == RunCancelling {
			return CheckpointRecord{}, fmt.Errorf("%w: run %s still has active work", ErrCheckpointFailed, record.RunID)
		}
		for _, task := range run.Tasks {
			switch task.State {
			case TaskAssigned, TaskRunning, TaskWaitingTool, TaskWaitingAgent:
				return CheckpointRecord{}, fmt.Errorf("%w: task %s is still %s", ErrCheckpointFailed, task.TaskID, task.State)
			}
		}
	}
	return e.checkpoints.RestoreCheckpoint(ctx, checkpointID)
}

// GetCheckpoint returns the canonical durable checkpoint record.
func (e *Engine) GetCheckpoint(checkpointID string) (CheckpointRecord, error) {
	if e.checkpoints == nil {
		return CheckpointRecord{}, fmt.Errorf("%w: checkpoint engine unavailable", ErrCheckpointFailed)
	}
	return e.checkpoints.GetCheckpoint(checkpointID)
}

// VerifyCheckpoint re-reads a checkpoint's snapshot without restoring it.
func (e *Engine) VerifyCheckpoint(checkpointID string) (SnapshotCheck, error) {
	if e.checkpoints == nil {
		return SnapshotCheck{}, fmt.Errorf("%w: checkpoint engine unavailable", ErrCheckpointFailed)
	}
	return e.checkpoints.VerifySnapshot(checkpointID)
}

// DiffCheckpoints compares two intact snapshots without restoring either.
func (e *Engine) DiffCheckpoints(fromID, toID string, limit int) (SnapshotDiff, error) {
	if e.checkpoints == nil {
		return SnapshotDiff{}, fmt.Errorf("%w: checkpoint engine unavailable", ErrCheckpointFailed)
	}
	return e.checkpoints.DiffSnapshots(fromID, toID, limit)
}

// CaptureCheckpoint snapshots current workspace state.
func (e *Engine) CaptureCheckpoint(ctx context.Context, runID, taskID, reason string) (CheckpointRecord, error) {
	if e.checkpoints == nil {
		return CheckpointRecord{}, fmt.Errorf("%w: checkpoint engine unavailable", ErrCheckpointFailed)
	}
	return e.checkpoints.CaptureCheckpoint(ctx, runID, taskID, reason)
}

func nowUTC() time.Time {
	return time.Now().UTC()
}

// nativeProviderApprovalOperations lists every operation type that identifies a
// provider-native approval nested inside a running Process 05 task. Such an
// approval may only be decided through its adapter bridge, never as an ordinary
// task approval, because the provider turn it belongs to is still live.
//
// A provider added here without its bridge would be refused rather than
// mis-decided, so this list stays fail-closed as new providers land.
var nativeProviderApprovalOperations = map[string]struct{}{
	"CODEX_APP_SERVER_NATIVE": {},
	"CLAUDE_STREAM_NATIVE":    {},
}

// IsNativeProviderApproval reports whether an operation type denotes a
// provider-native approval bound to a live turn.
func IsNativeProviderApproval(operationType string) bool {
	_, ok := nativeProviderApprovalOperations[operationType]
	return ok
}

// ValidateRunGoal rejects authority bound to a superseded goal revision. The
// revision change itself durably invalidates bindings; historical runs and
// approvals remain readable without granting permission to continue.
func (e *Engine) ValidateRunGoal(ctx context.Context, run ExecutionRun) error {
	return e.validateRunGoal(ctx, run, true)
}

func (e *Engine) validateRunGoal(ctx context.Context, run ExecutionRun, requireActiveRevision bool) error {
	// Native sessions without a goal binding do not depend on a goal revision.
	if run.GoalID == "" {
		return nil
	}
	target := run.SessionID
	if target == "" {
		target = run.GoalID
	}
	goal, err := e.goalReader.GetActiveGoalContract(ctx, target)
	if err != nil {
		return fmt.Errorf("%w: read current goal: %v", ErrRunBlocked, err)
	}
	if goal.Confirmation == model.ConfirmationCancelled {
		return fmt.Errorf("%w: goal is cancelled", ErrRunBlocked)
	}
	if goal.ID != run.GoalID || goal.ProjectID != string(run.ProjectID) || requireActiveRevision && goal.Revision != run.GoalRevision {
		return fmt.Errorf("%w: run goal binding is stale (goal %s revision %d, run revision %d)", ErrRunBlocked, goal.ID, goal.Revision, run.GoalRevision)
	}
	return nil
}

// cancellationReason is the failure text of a task error. A cancellation
// names the source its context recorded, or says plainly that the source is
// unknown, instead of a bare "context canceled".
func cancellationReason(ctx context.Context, err error) string {
	if !errors.Is(err, context.Canceled) {
		return err.Error()
	}
	if cause := context.Cause(ctx); cause != nil && cause != context.Canceled {
		return cause.Error() + " (" + err.Error() + ")"
	}
	return "cancelled; the source is unknown (" + err.Error() + ")"
}
