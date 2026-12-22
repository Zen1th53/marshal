package execution

import (
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// Common execution errors.
var (
	ErrRunNotFound             = errors.New("execution run not found")
	ErrRunConflict             = errors.New("execution run conflict")
	ErrRunInvalid              = errors.New("execution run invalid")
	ErrRunBlocked              = errors.New("execution run blocked")
	ErrInvalidStateTransition  = errors.New("invalid state transition")
	ErrLeaseConflict           = errors.New("execution lease conflict")
	ErrLeaseExpired            = errors.New("execution lease expired")
	ErrUnauthorizedWorker      = errors.New("unauthorized worker")
	ErrApprovalRequired        = errors.New("hard approval required")
	ErrApprovalDenied          = errors.New("approval denied")
	ErrApprovalTOCTOUViolation = errors.New("approval TOCTOU violation: action or state has changed")
	ErrConstraintViolation     = errors.New("constraint violation")
	ErrDriftDetected           = errors.New("execution alignment drift detected")
	ErrBudgetExhausted         = errors.New("execution budget exhausted")
	ErrCheckpointFailed        = errors.New("checkpoint creation or restoration failed")
	ErrRetryLoopExceeded       = errors.New("retry limit or ping-pong loop exceeded")
	ErrEvidenceMissing         = errors.New("required verification evidence missing")
	ErrIsolationCompromised    = errors.New("filesystem or worktree isolation compromised")
)

// RunState represents the lifecycle state of an ExecutionRun.
type RunState string

const (
	RunReady                   RunState = "READY"
	RunRunning                 RunState = "RUNNING"
	RunPaused                  RunState = "PAUSED"
	RunNeedsApproval           RunState = "NEEDS_APPROVAL"
	RunBlocked                 RunState = "BLOCKED"
	RunCancelling              RunState = "CANCELLING"
	RunCancelled               RunState = "CANCELLED"
	RunFailed                  RunState = "FAILED"
	RunDonePendingVerification RunState = "DONE_PENDING_VERIFICATION"
)

// IsTerminal reports whether the run state is terminal.
func (s RunState) IsTerminal() bool {
	return s == RunCancelled || s == RunFailed || s == RunDonePendingVerification
}

// RunPhase represents the current phase of the execution lifecycle.
type RunPhase string

const (
	PhaseInit             RunPhase = "INIT"
	PhaseScheduling       RunPhase = "SCHEDULING"
	PhaseExecuting        RunPhase = "EXECUTING"
	PhasePaused           RunPhase = "PAUSED"
	PhaseAwaitingApproval RunPhase = "AWAITING_APPROVAL"
	PhaseRecovering       RunPhase = "RECOVERING"
	PhaseCompletedPending RunPhase = "COMPLETED_PENDING_VERIFY"
	PhaseTerminated       RunPhase = "TERMINATED"
)

// TaskExecutionState represents the state of an individual task during execution.
type TaskExecutionState string

const (
	TaskPending                TaskExecutionState = "PENDING"
	TaskReady                  TaskExecutionState = "READY"
	TaskAssigned               TaskExecutionState = "ASSIGNED"
	TaskRunning                TaskExecutionState = "RUNNING"
	TaskWaitingTool            TaskExecutionState = "WAITING_TOOL"
	TaskWaitingAgent           TaskExecutionState = "WAITING_AGENT"
	TaskNeedsApproval          TaskExecutionState = "NEEDS_APPROVAL"
	TaskBlocked                TaskExecutionState = "BLOCKED"
	TaskPaused                 TaskExecutionState = "PAUSED"
	TaskFailed                 TaskExecutionState = "FAILED"
	TaskCompletedPendingVerify TaskExecutionState = "COMPLETED_PENDING_VERIFY"
	TaskCancelled              TaskExecutionState = "CANCELLED"
)

// IsTerminal reports whether the task execution state is terminal.
func (s TaskExecutionState) IsTerminal() bool {
	return s == TaskCompletedPendingVerify || s == TaskFailed || s == TaskCancelled || s == TaskBlocked
}

// LeaseStatus represents the state of a resource lease.
type LeaseStatus string

const (
	LeaseActive   LeaseStatus = "ACTIVE"
	LeaseExpired  LeaseStatus = "EXPIRED"
	LeaseReleased LeaseStatus = "RELEASED"
	LeaseRevoked  LeaseStatus = "REVOKED"
)

// ApprovalStatus represents the state of a runtime approval request.
type ApprovalStatus string

const (
	ApprovalRequested   ApprovalStatus = "REQUESTED"
	ApprovalApproved    ApprovalStatus = "APPROVED"
	ApprovalDenied      ApprovalStatus = "DENIED"
	ApprovalExpired     ApprovalStatus = "EXPIRED"
	ApprovalInvalidated ApprovalStatus = "INVALIDATED"
	ApprovalSuperseded  ApprovalStatus = "SUPERSEDED"
	ApprovalClosed      ApprovalStatus = "CLOSED"
	ApprovalInterrupted ApprovalStatus = "INTERRUPTED"
	// ApprovalConsumed is a successful, one-shot use of an exact approval.
	// It must remain distinct from INVALIDATED, which denotes a stale or
	// tampered binding and must never resume provider work.
	ApprovalConsumed ApprovalStatus = "CONSUMED"
)

// IsTerminal reports whether the approval status can no longer be decided or consumed.
func (s ApprovalStatus) IsTerminal() bool {
	switch s {
	case ApprovalDenied, ApprovalExpired, ApprovalInvalidated, ApprovalSuperseded, ApprovalClosed, ApprovalInterrupted, ApprovalConsumed:
		return true
	default:
		return false
	}
}

// EvidenceStatus represents the freshness and validity of an evidence record.
type EvidenceStatus string

const (
	EvidenceValid       EvidenceStatus = "VALID"
	EvidenceStale       EvidenceStatus = "STALE"
	EvidenceInvalidated EvidenceStatus = "INVALIDATED"
)

// ClaimStatus represents the epistemic status of an agent claim during execution.
type ClaimStatus string

const (
	ClaimUnsupported ClaimStatus = "UNSUPPORTED"
	ClaimSupported   ClaimStatus = "SUPPORTED"
	ClaimVerified    ClaimStatus = "VERIFIED"
	ClaimContested   ClaimStatus = "CONTESTED"
	ClaimStale       ClaimStatus = "STALE"
	ClaimInvalidated ClaimStatus = "INVALIDATED"
)

// IntentStage represents crash consistency two-phase intent lifecycle stages.
type IntentStage string

const (
	IntentPrepared       IntentStage = "PREPARED"
	IntentStarted        IntentStage = "STARTED"
	IntentEffectObserved IntentStage = "EFFECT_OBSERVED"
	IntentCommitted      IntentStage = "COMMITTED"
)

// DeliveryMode controls how a completed task hands in its changes.
type DeliveryMode string

const (
	DeliveryReconcile      DeliveryMode = ""
	DeliveryPreserveBranch DeliveryMode = "preserve_branch"
)

// ExecutionRun represents the durable canonical run entity in Process 05.
type ExecutionRun struct {
	// RetainedMerges binds results already integrated by the owning Marshal run.
	// They can satisfy dependencies without claiming new execution evidence.
	RetainedMerges map[string]string `json:"retained_merges,omitempty"`
	// Task lanes isolate execution CAS/native authority without changing the approved parent plan.
	ParentRunID    string                        `json:"parent_run_id,omitempty"`
	LaneTaskID     string                        `json:"lane_task_id,omitempty"`
	ParentBinding  string                        `json:"parent_binding,omitempty"`
	TaskLanes      map[string]string             `json:"task_lanes,omitempty"`
	TaskLaneStates map[string]TaskExecutionState `json:"task_lane_states,omitempty"`
	// TaskProviderSwitches records operator provider switches of lane-parent
	// tasks, each with the lane bindings it superseded.
	TaskProviderSwitches map[string]ProviderSwitch `json:"task_provider_switches,omitempty"`
	// TaskLaneBaseAdvances records lane-parent tasks whose next attempt
	// starts from a newer base (AdvanceTaskLaneBase), with the superseded
	// attempt bindings.
	TaskLaneBaseAdvances    map[string]LaneBaseAdvance `json:"task_lane_base_advances,omitempty"`
	ParallelCallsReserved   int                        `json:"parallel_calls_reserved,omitempty"`
	ParallelRetriesReserved int                        `json:"parallel_retries_reserved,omitempty"`

	Delivery            DeliveryMode                `json:"delivery,omitempty"`
	BaseCommit          string                      `json:"base_commit,omitempty"`
	SelectedTask        string                      `json:"selected_task,omitempty"`
	RunID               string                      `json:"run_id"`
	Version             int64                       `json:"version"` // CAS concurrency version
	ProjectID           projectid.ID                `json:"project_id"`
	SessionID           string                      `json:"session_id"`
	GoalID              string                      `json:"goal_id"`
	GoalRevision        int64                       `json:"goal_revision"`
	PlanID              string                      `json:"plan_id"`
	PlanVersion         int64                       `json:"plan_version"`
	State               RunState                    `json:"state"`
	StoppedByOperator   bool                        `json:"stopped_by_operator,omitempty"`
	Mode                plan.Mode                   `json:"mode"`
	CurrentPhase        RunPhase                    `json:"current_phase"`
	ConstitutionVersion constitution.Version        `json:"constitution_version"`
	Tasks               map[string]TaskExecution    `json:"tasks"`
	ActiveWorkers       map[string]WorkerDescriptor `json:"active_workers,omitempty"`
	Leases              map[string]Lease            `json:"leases,omitempty"`
	Approvals           map[string]RuntimeApproval  `json:"approvals,omitempty"`
	Checkpoints         []CheckpointRecord          `json:"checkpoints,omitempty"`
	EvidenceRecords     []ExecutionEvidence         `json:"evidence_records,omitempty"`
	ClaimRecords        []ExecutionClaim            `json:"claim_records,omitempty"`
	Evidence            []EvidenceRef               `json:"evidence,omitempty"`
	BudgetConsumed      BudgetUsage                 `json:"budget_consumed"`
	ProviderCalls       []ProviderCallMeta          `json:"provider_calls,omitempty"`
	Failures            []RunFailure                `json:"failures,omitempty"`
	Handoffs            []TypedHandoff              `json:"handoffs,omitempty"`
	PolicySnapshot      string                      `json:"policy_snapshot,omitempty"`
	OriginalRequest     string                      `json:"original_request"`
	HardConstraints     []string                    `json:"hard_constraints,omitempty"`
	Provenance          RunProvenance               `json:"provenance"`
	StartedAt           time.Time                   `json:"started_at"`
	UpdatedAt           time.Time                   `json:"updated_at"`
	EndedAt             *time.Time                  `json:"ended_at,omitempty"`
}

// TaskExecution tracks execution state of a task inside a run.
type TaskExecution struct {
	// RunID is repeated on the task deliberately: a provider-native lifecycle
	// callback must be bound to the owning Process 05 run and may never infer
	// that ownership from a task label.
	RunID             string             `json:"run_id,omitempty"`
	RunRevision       int64              `json:"run_revision,omitempty"`
	TaskID            string             `json:"task_id"`
	CanonicalTaskID   string             `json:"canonical_task_id,omitempty"`
	Description       string             `json:"description"`
	AssignedRole      string             `json:"assigned_role"`
	AssignedAgent     string             `json:"assigned_agent"`
	AssignedHarness   string             `json:"assigned_harness"`
	AssignedModel     string             `json:"assigned_model"`
	FallbackHarnesses []string           `json:"fallback_harnesses,omitempty"`
	State             TaskExecutionState `json:"state"`
	Dependencies      []string           `json:"dependencies,omitempty"`
	Mutates           bool               `json:"mutates"`
	TargetFiles       []string           `json:"target_files,omitempty"`
	LeaseID           string             `json:"lease_id,omitempty"`
	WorktreePath      string             `json:"worktree_path,omitempty"`
	BaseCommit        string             `json:"base_commit,omitempty"`
	ResultCommit      string             `json:"result_commit,omitempty"`
	RebuildReplay     *worktree.Replay   `json:"rebuild_replay,omitempty"`
	NativeTurn        *NativeTurnBinding `json:"native_turn,omitempty"`
	Alignment         *AlignmentRecord   `json:"alignment,omitempty"`
	RequiredEvidence  []string           `json:"required_evidence,omitempty"`
	CollectedEvidence []string           `json:"collected_evidence,omitempty"`
	ApprovalRequired  bool               `json:"approval_required"`
	ApprovalID        string             `json:"approval_id,omitempty"`
	CheckpointsBefore []string           `json:"checkpoints_before,omitempty"`
	Attempts          int                `json:"attempts"`
	LastFingerprint   string             `json:"last_fingerprint,omitempty"`
	LastFailureReason string             `json:"last_failure_reason,omitempty"`
	OutputArtifacts   []string           `json:"output_artifacts,omitempty"`
	StartedAt         *time.Time         `json:"started_at,omitempty"`
	CompletedAt       *time.Time         `json:"completed_at,omitempty"`
	UpdatedAt         time.Time          `json:"updated_at"`

	// ManualAttemptID ties worker interruption to the exact owner request.
	ManualAttemptID    string `json:"manual_attempt_id,omitempty"`
	InterruptedAttempt int    `json:"interrupted_attempt,omitempty"`
	// LastWorktree is where the interrupted attempt worked. The owner can take it over.
	LastWorktree string `json:"last_worktree,omitempty"`
	// DependencyReturnCommit identifies the hand-in superseded by a rebuild.
	DependencyReturnCommit string `json:"dependency_return_commit,omitempty"`
}

// NativeTurnBinding is the durable, redacted identity of an in-flight native
// provider turn. It contains no prompt, command, provider payload, or
// credential material. The binding is persisted with the canonical Process 05
// run so restart recovery can refuse a moved worktree, constraint package, or
// run revision instead of starting an unbound replacement turn.
type NativeTurnBinding struct {
	Provider         string `json:"provider"`
	ThreadID         string `json:"thread_id"`
	TurnID           string `json:"turn_id"`
	SessionID        string `json:"session_id,omitempty"`
	Worktree         string `json:"worktree"`
	WorktreeDigest   string `json:"worktree_digest"`
	Model            string `json:"model,omitempty"`
	ConstraintDigest string `json:"constraint_digest"`
	RunRevision      int64  `json:"run_revision"`
	CheckpointID     string `json:"checkpoint_id,omitempty"`
	CheckpointDigest string `json:"checkpoint_digest,omitempty"`
	State            string `json:"state"`
}

// WorkerDescriptor describes an active worker executing under MARSHAL governance.
type WorkerDescriptor struct {
	AgentID       string    `json:"agent_id"`
	Role          string    `json:"role"`
	Harness       string    `json:"harness"`
	Model         string    `json:"model"`
	TaskID        string    `json:"task_id"`
	LeaseID       string    `json:"lease_id"`
	WorktreePath  string    `json:"worktree_path,omitempty"`
	ProcessID     int       `json:"process_id,omitempty"`
	LaunchedAt    time.Time `json:"launched_at"`
	LastHeartbeat time.Time `json:"last_heartbeat"`
}

// Lease records exclusive ownership for task mutation.
type Lease struct {
	LeaseID            string      `json:"lease_id"`
	RunID              string      `json:"run_id"`
	TaskID             string      `json:"task_id"`
	AgentID            string      `json:"agent_id"`
	Role               string      `json:"role"`
	Status             LeaseStatus `json:"status"`
	AcquiredAt         time.Time   `json:"acquired_at"`
	ExpiresAt          time.Time   `json:"expires_at"`
	HeartbeatAt        time.Time   `json:"heartbeat_at"`
	ScopedResources    []string    `json:"scoped_resources"`
	MutationScope      string      `json:"mutation_scope"`
	WorktreePath       string      `json:"worktree_path,omitempty"`
	TakeoverProvenance string      `json:"takeover_provenance,omitempty"`
}

// ApprovalIdentity is the authoritative request identity for an approval ticket.
type ApprovalIdentity struct {
	ApprovalID  string     `json:"approval_id"`
	RunID       string     `json:"run"`
	TaskID      string     `json:"task"`
	Attempt     int        `json:"attempt"`
	ScopeDigest string     `json:"scope_digest"`
	Authority   string     `json:"authority"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

// RuntimeApproval records a hard gated action requiring explicit human decision.
type RuntimeApproval struct {
	Revision           int64          `json:"revision,omitempty"`
	RequestedBy        string         `json:"requested_by,omitempty"`
	HardViolation      bool           `json:"hard_violation,omitempty"`
	DecisionCommandKey string         `json:"decision_command_key,omitempty"`
	ApprovalID         string         `json:"approval_id"`
	RunID              string         `json:"run_id"`
	TaskID             string         `json:"task_id"`
	PlanID             string         `json:"plan_id"`
	PlanVersion        int64          `json:"plan_version"`
	Attempt            int            `json:"attempt,omitempty"`
	OperationType      string         `json:"operation_type"`
	TargetResource     string         `json:"target_resource"`
	RiskLevel          model.Risk     `json:"risk_level"`
	Scope              string         `json:"scope"`
	ScopeDigest        string         `json:"scope_digest,omitempty"`
	Authority          string         `json:"authority,omitempty"`
	DiffPreview        string         `json:"diff_preview,omitempty"`
	ActionDigest       string         `json:"action_digest"`
	StateDigest        string         `json:"state_digest"`
	Status             ApprovalStatus `json:"status"`
	ApprovedBy         string         `json:"approved_by,omitempty"`
	DecisionReason     string         `json:"decision_reason,omitempty"`
	ReplacementID      string         `json:"replacement_id,omitempty"`
	Revoked            bool           `json:"revoked,omitempty"`
	RevokedAt          *time.Time     `json:"revoked_at,omitempty"`
	RevokedReason      string         `json:"revoked_reason,omitempty"`
	CreatedAt          time.Time      `json:"created_at"`
	ResolvedAt         *time.Time     `json:"resolved_at,omitempty"`
	ExpiresAt          *time.Time     `json:"expires_at,omitempty"`
}

// Identity returns the authoritative request identity for this approval.
func (a RuntimeApproval) Identity() ApprovalIdentity {
	attempt := a.Attempt
	if attempt <= 0 {
		attempt = 1
	}
	scopeDigest := a.ScopeDigest
	if scopeDigest == "" {
		scopeDigest = ComputeScopeDigest(a.PlanID, a.PlanVersion, a.OperationType, a.TargetResource, a.Scope, a.ActionDigest)
	}
	authority := a.Authority
	if authority == "" {
		authority = defaultTaskApprovalAuthority()
	}
	return ApprovalIdentity{
		ApprovalID:  a.ApprovalID,
		RunID:       a.RunID,
		TaskID:      a.TaskID,
		Attempt:     attempt,
		ScopeDigest: scopeDigest,
		Authority:   authority,
		CreatedAt:   a.CreatedAt,
		ExpiresAt:   a.ExpiresAt,
	}
}

// CheckpointRecord records a durable rollback boundary.
type CheckpointRecord struct {
	CheckpointID string `json:"checkpoint_id"`
	RunID        string `json:"run_id"`
	TaskID       string `json:"task_id"`
	ProjectID    string `json:"project_id"`
	GitCommit    string `json:"git_commit"`
	WorktreePath string `json:"worktree_path,omitempty"`
	StateDigest  string `json:"state_digest"`
	// SnapshotDigest binds the complete captured file tree. StateDigest binds
	// checkpoint metadata; it cannot detect bytes changed inside the snapshot.
	SnapshotDigest string     `json:"snapshot_digest,omitempty"`
	Reason         string     `json:"reason"`
	DetailsJSON    string     `json:"details_json,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	RestoredAt     *time.Time `json:"restored_at,omitempty"`
}

// TypedHandoff records a structured handover between workers.
type TypedHandoff struct {
	HandoffID       string             `json:"handoff_id"`
	RunID           string             `json:"run_id"`
	TaskID          string             `json:"task_id"`
	FromAgent       string             `json:"from_agent"`
	ToAgent         string             `json:"to_agent"`
	Reason          string             `json:"reason"`
	CurrentState    TaskExecutionState `json:"current_state"`
	CompletedWork   []string           `json:"completed_work,omitempty"`
	RemainingWork   []string           `json:"remaining_work,omitempty"`
	HardConstraints []string           `json:"hard_constraints,omitempty"`
	EvidenceRefs    []string           `json:"evidence_refs,omitempty"`
	Blockers        []string           `json:"blockers,omitempty"`
	CheckpointID    string             `json:"checkpoint_id,omitempty"`
	NextAction      string             `json:"next_action"`
	Timestamp       time.Time          `json:"timestamp"`
}

// BudgetUsage tracks actual measured resource consumption.
type BudgetUsage struct {
	ModelCalls        int     `json:"model_calls"`
	InputTokens       int64   `json:"input_tokens"`
	OutputTokens      int64   `json:"output_tokens"`
	TotalCostUSD      float64 `json:"total_cost_usd"`
	WallClockMs       int64   `json:"wall_clock_ms"`
	ToolCalls         int     `json:"tool_calls"`
	Retries           int     `json:"retries"`
	Handoffs          int     `json:"handoffs"`
	RateLimitCount    int     `json:"rate_limit_count"`
	RetryAfterSeconds float64 `json:"retry_after_seconds,omitempty"`
}

// ProviderCallMeta records metadata for provider invocation.
type ProviderCallMeta struct {
	CallID       string    `json:"call_id"`
	TaskID       string    `json:"task_id"`
	Harness      string    `json:"harness"`
	Model        string    `json:"model"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	DurationMs   int64     `json:"duration_ms"`
	Timestamp    time.Time `json:"timestamp"`
	HTTPStatus   int       `json:"http_status,omitempty"`
	RetryAfter   string    `json:"retry_after,omitempty"`
}

// RunFailure captures structured failure information.
type RunFailure struct {
	TaskID        string                   `json:"task_id,omitempty"`
	Stage         string                   `json:"stage"`
	Reason        string                   `json:"reason"`
	Fingerprint   string                   `json:"fingerprint,omitempty"`
	Recoverable   bool                     `json:"recoverable"`
	Timestamp     time.Time                `json:"timestamp"`
	ProviderLimit *ProviderLimitFailure    `json:"provider_limit,omitempty"`
	Interruption  model.WorkerInterruption `json:"interruption,omitempty"`
}

// ProviderLimitFailure records a provider-reported limit and its reset, if known.
type ProviderLimitFailure struct {
	ResetAt time.Time `json:"reset_at"`
}

// RunProvenance captures environment and git identity at run time.
type RunProvenance struct {
	GitCommit   string `json:"git_commit"`
	GitBranch   string `json:"git_branch"`
	RepoRoot    string `json:"repo_root"`
	HostName    string `json:"host_name"`
	MARSHALHash string `json:"marshal_hash,omitempty"`
}

// EvidenceRef references an evidence record.
type EvidenceRef struct {
	ProviderObservation *ProviderObservation `json:"provider_observation,omitempty"`
	EvidenceID          string               `json:"evidence_id"`
	TaskID              string               `json:"task_id"`
	Type                string               `json:"type"`
	Digest              string               `json:"digest"`
	Status              EvidenceStatus       `json:"status"`
	CapturedAt          time.Time            `json:"captured_at"`
	WorktreePath        string               `json:"worktree_path,omitempty"`
}

// ExecutionEvidence is a raw evidence record from tool execution.
type ExecutionEvidence struct {
	ProviderObservation *ProviderObservation `json:"provider_observation,omitempty"`
	EvidenceID          string               `json:"evidence_id"`
	RunID               string               `json:"run_id"`
	TaskID              string               `json:"task_id"`
	ToolName            string               `json:"tool_name"`
	Args                []string             `json:"args,omitempty"`
	Cwd                 string               `json:"cwd"`
	CommandDigest       string               `json:"command_digest"`
	ExitCode            int                  `json:"exit_code"`
	WorkerReply         string               `json:"worker_reply,omitempty"`
	StdoutSummary       string               `json:"stdout_summary"`
	StderrSummary       string               `json:"stderr_summary"`
	OutputDigest        string               `json:"output_digest"`
	RawArtifactRef      string               `json:"raw_artifact_ref,omitempty"`
	GitCommit           string               `json:"git_commit,omitempty"`
	WorktreePath        string               `json:"worktree_path,omitempty"`
	BinaryPath          string               `json:"binary_path,omitempty"`
	BinaryVersion       string               `json:"binary_version,omitempty"`
	BinarySHA256        string               `json:"binary_sha256,omitempty"`
	Status              EvidenceStatus       `json:"status"`
	DurationMs          int64                `json:"duration_ms"`
	RelevantFiles       []string             `json:"relevant_files,omitempty"`
	CreatedAt           time.Time            `json:"created_at"`
	StaleAt             *time.Time           `json:"stale_at,omitempty"`
	StaleReason         string               `json:"stale_reason,omitempty"`
}

// ExecutionClaim represents a claim submitted during execution.
type ExecutionClaim struct {
	ClaimID       string      `json:"claim_id"`
	RunID         string      `json:"run_id"`
	TaskID        string      `json:"task_id"`
	AgentID       string      `json:"agent_id"`
	ClaimText     string      `json:"claim_text"`
	Status        ClaimStatus `json:"status"`
	EvidenceRefs  []string    `json:"evidence_refs,omitempty"`
	Contradiction string      `json:"contradiction,omitempty"`
	CreatedAt     time.Time   `json:"created_at"`
	UpdatedAt     time.Time   `json:"updated_at"`
}

// JournalEvent represents an append-only event in the execution journal.
type JournalEvent struct {
	EventID     int64     `json:"event_id"`
	RunID       string    `json:"run_id"`
	TaskID      string    `json:"task_id,omitempty"`
	Timestamp   time.Time `json:"timestamp"`
	Actor       string    `json:"actor"`
	EventType   string    `json:"event_type"`
	StateBefore string    `json:"state_before,omitempty"`
	StateAfter  string    `json:"state_after,omitempty"`
	ActionRef   string    `json:"action_ref,omitempty"`
	Summary     string    `json:"summary"`
	PayloadJSON string    `json:"payload_json,omitempty"`
	Digest      string    `json:"digest,omitempty"`
}

// ExecutionIntent represents a two-phase durable intent for crash consistency.
type ExecutionIntent struct {
	IntentID       string      `json:"intent_id"`
	RunID          string      `json:"run_id"`
	TaskID         string      `json:"task_id"`
	IdempotencyKey string      `json:"idempotency_key"`
	Stage          IntentStage `json:"stage"`
	Operation      string      `json:"operation"`
	DetailsJSON    string      `json:"details_json,omitempty"`
	CreatedAt      time.Time   `json:"created_at"`
	UpdatedAt      time.Time   `json:"updated_at"`
}

// Process06HandoffBundle contains all information needed for Process 06 verification.
type Process06HandoffBundle struct {
	ProjectID               projectid.ID          `json:"project_id"`
	GoalID                  string                `json:"goal_id"`
	GoalRevision            int64                 `json:"goal_revision"`
	PlanID                  string                `json:"plan_id"`
	PlanVersion             int64                 `json:"plan_version"`
	RunID                   string                `json:"run_id"`
	RunVersion              int64                 `json:"run_version"`
	FinalState              RunState              `json:"final_state"`
	FinalGitTree            string                `json:"final_git_tree"`
	Tasks                   []TaskExecution       `json:"tasks"`
	Claims                  []ExecutionClaim      `json:"claims"`
	EvidenceBundle          []ExecutionEvidence   `json:"evidence_bundle"`
	Checkpoints             []CheckpointRecord    `json:"checkpoints"`
	Approvals               []RuntimeApproval     `json:"approvals"`
	BudgetConsumed          BudgetUsage           `json:"budget_consumed"`
	VerificationObligations plan.VerificationPlan `json:"verification_obligations"`
	Contradictions          []string              `json:"contradictions,omitempty"`
	Limitations             []string              `json:"limitations,omitempty"`
	CompletedAt             time.Time             `json:"completed_at"`
}

// LaneBaseAdvance records that a lane-parent task's next attempt starts from
// a newer base than its previous attempt: sibling tasks merged meanwhile, so
// the rework is rebuilt on the integration head that holds them.
type LaneBaseAdvance struct {
	// Base is the base the next attempt opens from.
	Base string `json:"base"`
	// PriorBindings are the superseded attempts' bindings.
	PriorBindings []string `json:"prior_bindings,omitempty"`
}

// ProviderSwitch is an operator's durable switch of one lane-parent task to
// another provider within its approved plan version.
type ProviderSwitch struct {
	From          string   `json:"from"`
	To            string   `json:"to"`
	Model         string   `json:"model"`
	Receipt       string   `json:"receipt"`
	PriorBindings []string `json:"prior_bindings,omitempty"`
}
