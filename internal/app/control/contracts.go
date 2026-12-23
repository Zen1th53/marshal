// Package control defines copied client data and typed operations. It has no
// persistence or terminal dependencies. The initial adapter is in-process only.
package control

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/adapter/claude"
	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/resources"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/verification"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

type Client interface {
	Snapshot(context.Context, Query) (Snapshot, error)
	Submit(context.Context, Command) (Receipt, error)
	Receipt(context.Context, string) (Receipt, error)
	Subscribe(context.Context, Cursor) (Subscription, error)
}
type Host interface {
	Client
	Shutdown(context.Context) error
}

// Query is closed to the read operations supported by this version.
type Query interface{ query() }
type Runs struct{}

func (Runs) query() {}

type Run struct{ ID string }

func (Run) query() {}

// Operation uses the existing Board operation names, with no key events or
// arbitrary operation strings. Add a named payload when extending the union.
type Operation interface {
	operation()
	Name() string
}
type RunPause struct{}

func (RunPause) operation()   {}
func (RunPause) Name() string { return "run/pause" }

// RunInterrupt stops an active turn and leaves the execution resumable.
type RunInterrupt struct{}

func (RunInterrupt) operation()   {}
func (RunInterrupt) Name() string { return "run/interrupt" }

type RunResume struct{}

func (RunResume) operation()   {}
func (RunResume) Name() string { return "run/resume" }

type RunStop struct{}

func (RunStop) operation()   {}
func (RunStop) Name() string { return "run/stop" }

// MarshalPlan starts planning under host lifetime.
type MarshalPlan struct{ Goal string }

func (MarshalPlan) operation()   {}
func (MarshalPlan) Name() string { return "marshal/plan" }

// ManualPlanning invokes an explicit stage against the goal in the command envelope.
type ManualPlanning struct {
	Stage, Text, TaskDigest string
	ReviewProvider          string `json:",omitempty"`
	Source                  string `json:",omitempty"`
}

// ManualCancelOwnerSequence stops a saved owner order even after switching
// work modes.
const ManualCancelOwnerSequence = "cancel-order"

// Manual planning source labels affect only the wording of operator replies.
const (
	SourceBoard = "on the Board"
	SourceChat  = "in the chat"
	SourceWeb   = "on the Web Board"
)

func (ManualPlanning) operation()   {}
func (ManualPlanning) Name() string { return "marshal/manual" }

// ManualPlanningResult is returned only to the submitting operator. ReviewURL
// is a private browser credential and is not stored in the host receipt journal.
type ManualPlanningResult struct{ Text, ReviewURL, RunID string }

// MarshalAmend proposes and applies an amendment within the approved scope.
// Changes requiring new approval remain pending without modifying the current plan.
type MarshalAmend struct{ Reason string }

func (MarshalAmend) operation()   {}
func (MarshalAmend) Name() string { return "marshal/amend" }

// MarshalAmendDecide binds a decision to the exact pending amendment.
// Applying it leaves the revised plan awaiting ordinary plan approval.
type MarshalAmendDecide struct {
	Digest  string
	Approve bool
}

func (MarshalAmendDecide) operation()   {}
func (MarshalAmendDecide) Name() string { return "marshal/amend-decide" }

// PendingAmendment is a copied preview; it grants no execution authority.
type PendingAmendment struct {
	Digest, Reason  string
	Revision        int64
	CurrentRevision int64
	Plan            plan.ExecutionPlan
	Tasks           []marshal.Task
}

type PlanApprovalSnapshot struct {
	PackDigest, Repository, BaseCommit, TargetRef                    string
	PlanVersion, Revision                                            int64
	PlanID, GoalID, ContractDigest, CanonicalScopeDigest             string
	GoalRevision                                                     int64
	RouteSummary, TeamSummary, VerificationSummary, TaskCheckSummary string
	AssignmentSummary                                                string
	PlanningMode                                                     string
	ReviewPolicySummary                                              string
}

// MarshalApprove binds approval to the exact reviewed plan and destination.
type MarshalApprove struct {
	Reviewed        PlanApprovalSnapshot
	Imported        bool `json:",omitempty"`
	ResumeAmendment bool `json:",omitempty"`
}

func (MarshalApprove) operation()   {}
func (MarshalApprove) Name() string { return "marshal/approve" }

// MarshalUsePlan binds the current approved canonical plan and starts it.
type MarshalUsePlan struct {
	PlanID      string
	PlanVersion int64
}

func (MarshalUsePlan) operation()   {}
func (MarshalUsePlan) Name() string { return "marshal/use-plan" }

// MarshalClose authorizes delivery of the run at ExpectedRevision.
type MarshalClose struct{}

func (MarshalClose) operation()   {}
func (MarshalClose) Name() string { return "marshal/close" }

// MarshalAuthorizeDelivery grants standing delivery for the reviewed scope and
// resumes the run under host lifetime.
type MarshalAuthorizeDelivery struct{ Digest string }

func (MarshalAuthorizeDelivery) operation()   {}
func (MarshalAuthorizeDelivery) Name() string { return "marshal/authorize-delivery" }

type MarshalExecute struct{}

func (MarshalExecute) operation()   {}
func (MarshalExecute) Name() string { return "marshal/execute" }

type MarshalResume struct {
	StalledTask    string `json:",omitempty"`
	StalledAttempt int    `json:",omitempty"`
	// ByItself marks a resume no key or click of the owner started. The host
	// runs it without the owner's authority, whoever sends it. The retry of a
	// stalled task is always one.
	ByItself bool `json:",omitempty"`
}

func (MarshalResume) operation()   {}
func (MarshalResume) Name() string { return "marshal/resume" }

// StallRetryKey identifies the single automatic retry of a task attempt.
func (op MarshalResume) StallRetryKey(runID string) string {
	return fmt.Sprintf("stall-retry:%s:%s:%d", runID, op.StalledTask, op.StalledAttempt)
}

type MarshalStop struct{ AttemptID string }

func (MarshalStop) operation()   {}
func (MarshalStop) Name() string { return "marshal/stop" }

type MarshalExecution struct{ ID string }

func (MarshalExecution) query() {}

type MarshalDeliveryStop struct {
	Reason, Next string
	RetryClose   bool
}

type MarshalExecutionState struct {
	DeliveryStop               *MarshalDeliveryStop
	PendingAmendment           *PendingAmendment
	RunID, Provider, StopCause string
	Continuations              []string
	Run                        marshal.Run
	Running                    bool
	Error                      string
	RequestID                  string
}

type TaskRetry struct{}

func (TaskRetry) operation()   {}
func (TaskRetry) Name() string { return "task/retry" }

// MarshalRunAction submits a bound request to the durable run writer.
// Authority comes from the trusted caller context, never this payload.
type MarshalRunAction struct {
	Action, TaskID, Worker, Reason, TaskDigest string
	FreshSession                               bool
	SelfApproved                               bool
}

func (MarshalRunAction) operation()   {}
func (MarshalRunAction) Name() string { return "marshal/run-action" }

type ApprovalDecide struct {
	Digest, Reason string
	Approve        bool
}

func (ApprovalDecide) operation()   {}
func (ApprovalDecide) Name() string { return "approval/decide" }

type DecisionResult struct {
	ID, Kind, Status string
	Version          int64
}

// ChatSend hands a message to an agent. Without a Launch it goes to the
// conversation Session of the host, which keeps it under TurnID until the agent
// has it. Owner is then not used.
type ChatSend struct {
	Launch, Owner, Provider, Session, TurnID, Text string
	// Attachments are the IDs of pictures that were stored for the conversation,
	// joined with commas. It is one string so commands remain comparable for
	// replay checks.
	Attachments string `json:",omitempty"`
}

func (ChatSend) operation()   {}
func (ChatSend) Name() string { return "chat/send" }

// ChatDecide binds an owner answer to the retained provider launch and prompt.
// Input stays a string so commands remain comparable for replay checks.
// Without a Launch it answers a request in the conversation Session of the host:
// AskID is the ID of the recorded decision, and the answers to questions are in
// Message, as a JSON list.
type ChatDecide struct {
	Launch, Owner, Provider, Session             string
	AskID, AskProvider, ToolName, Input, Summary string
	Allow                                        bool
	Message                                      string
}

func (ChatDecide) operation()   {}
func (ChatDecide) Name() string { return "chat/decide" }

type Command struct {
	RequestID, ProjectID, SessionID, TargetID, IdempotencyKey string
	ExpectedRevision                                          int64
	Operation                                                 Operation
}
type TaskDTO struct {
	ID, CanonicalID, Description, State string
	Dependencies                        []string
}
type RunDTO struct {
	ID, SessionID, State string
	Revision             int64
	Tasks                []TaskDTO
}
type Snapshot struct {
	MarshalExecution MarshalExecutionState

	CodexBoundary struct{ Status, Reason string }

	AuthorityVerifyStateBackup viewdata.BackupProof

	NativeProviderModels providers.Catalog
	LocalCodexSkills     []codex.SkillInfo
	PreviewCodexSkill    string
	CodexPlugins         struct {
		Plugins []codex.PluginInfo
		Skills  []codex.SkillInfo
	}

	LatestMarshalRunID string
	LatestMarshalRun   viewdata.MarshalRecord[marshal.Run]
	MarshalDecisions   []events.Event

	AuthorityGetRun                     execution.ExecutionRun
	AuthorityCurrentRunID               string
	AuthorityTask                       model.Task
	AuthorityPendingApprovals           []*execution.RuntimeApproval
	AuthorityResolvedApprovals          []*execution.RuntimeApproval
	AuthorityApproval                   *execution.RuntimeApproval
	AuthorityCurrentPlan                viewdata.PlanState
	AuthorityCheckpoint                 execution.CheckpointRecord
	AuthorityCheckpoints                []execution.CheckpointRecord
	AuthorityExecutionPlan              plan.ExecutionPlan
	AuthorityVerification               verification.Session
	AuthorityCurrentVerification        verification.Session
	AuthorityAttestation                verification.CompletionAttestation
	AuthorityPlanTasks                  []model.Task
	AuthorityMemoryRecord               model.MemoryRecordV2
	AuthorityRecallRecent               []model.MemoryRecordV2
	AuthorityRuntimeStatus              viewdata.RuntimeStatus
	AuthorityCollectResources           resources.Snapshot
	AuthorityTokenMetadata              []auth.TokenRecord
	AuthorityCodexHealth                viewdata.CodexHealthReport
	AuthorityCodexDoctor                codex.DoctorReport
	AuthorityClaudeHealth               viewdata.ClaudeHealthReport
	AuthorityClaudeDoctor               claude.DoctorReport
	AuthorityCodexSessions              []viewdata.CodexSessionSummary
	AuthorityClaudeSessions             []viewdata.ClaudeSessionSummary
	AuthorityGoalProgress               viewdata.GoalProgress
	AuthorityDefaultCodexDispatchAgent  string
	AuthorityDefaultClaudeDispatchAgent string
	AuthoritySelectedCodexModel         string
	AuthoritySelectedClaudeModel        string

	MemoryOverview        viewdata.MemoryOverview
	MemoryRecord          model.MemoryRecordV2
	ProviderOverview      []viewdata.ProviderStatus
	PlanOverview          viewdata.PlanOverview
	VerifyOverview        viewdata.VerifyOverview
	SecurityOverview      viewdata.SecurityOverview
	ActiveGoal            model.GoalContract
	GoalRevision          model.GoalContract
	GoalTermination       *model.GoalTermination
	ActiveLease           model.ActiveLease
	Grant                 authz.RoleBinding
	SchemaVersion         int
	ObjectCount           int
	Settings              settingscatalog.Snapshot
	ExecutionPlan         plan.ExecutionPlan
	Tasks                 []model.Task
	Agents                []model.Agent
	Artifacts             []model.Artifact
	Events                []model.Event
	ExecutionRuns         []execution.ExecutionRun
	CodexModelPreference  model.ExecutionModelPreference
	ClaudeModelPreference model.ExecutionModelPreference
	ProviderModels        providers.Catalog

	Runs   []RunDTO
	Cursor Cursor
}
type ReceiptState uint8

const (
	Completed ReceiptState = iota + 1
	Accepted
	Failed
)

type Receipt struct {
	ManualPlanning *ManualPlanningResult `json:",omitempty"`
	RunState       string
	RunExecuting   bool
	RunCommand     marshal.RunCommand
	Decision       DecisionResult

	RequestID, TargetID string
	Revision            int64
	State               ReceiptState

	// Session is the private result of a session operation. A receipt can be
	// read without the operator credential, so it never leaves the process.
	Session *SessionOutcome `json:"-"`
}
type Cursor struct {
	HostEpoch string
	Sequence  uint64
}
type EventKind uint8

const (
	Invalidated EventKind = iota + 1
	ResyncRequired
	ObservationPublished
)

type Event struct {
	Cursor   Cursor
	Kind     EventKind
	TargetID string
	Revision int64
	// Observation is a copied, transient host reading. Subscribers may mutate
	// their copy without affecting the host or another subscriber.
	Observation *Observation
}

type Observation struct {
	Quotas []usage.Quota
	Host   *HostObservation
}

type HostObservation struct {
	Sample        hostwatch.Sample
	State         hostwatch.State
	Actions       []hostwatch.Action
	ThermalNotice string
}

func (o Observation) Clone() Observation {
	out := Observation{Quotas: cloneQuotas(o.Quotas)}
	if o.Host != nil {
		host := *o.Host
		host.Sample = cloneHostSample(o.Host.Sample)
		host.State.ActiveRules = cloneBoolMap(o.Host.State.ActiveRules)
		host.Actions = append([]hostwatch.Action(nil), o.Host.Actions...)
		out.Host = &host
	}
	return out
}

func cloneQuotas(in []usage.Quota) []usage.Quota {
	out := append([]usage.Quota(nil), in...)
	for i := range out {
		out[i].Windows = append([]usage.Window(nil), in[i].Windows...)
		out[i].Offer = append([]usage.ModelGroup(nil), in[i].Offer...)
	}
	return out
}

func cloneHostSample(in hostwatch.Sample) hostwatch.Sample {
	out := in
	out.CPUCoreTempC = make(map[string]float64, len(in.CPUCoreTempC))
	for k, v := range in.CPUCoreTempC {
		out.CPUCoreTempC[k] = v
	}
	out.NVMeTempC = make(map[string]float64, len(in.NVMeTempC))
	for k, v := range in.NVMeTempC {
		out.NVMeTempC[k] = v
	}
	out.DiskMounts = append([]hostwatch.DiskMountUsage(nil), in.DiskMounts...)
	out.GPUs = append([]hostwatch.GPUSample(nil), in.GPUs...)
	return out
}

func cloneBoolMap(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

type Subscription interface {
	Events() <-chan Event
	Close()
}
