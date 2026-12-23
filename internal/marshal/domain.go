package marshal

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/verification"
)

// Tier decodes historical run and task records.
type Tier string

const (
	Standard Tier = "standard"
	Ultra    Tier = "ultra"
)

// ExecutionRights bounds work the Marshal chat may perform itself. It is a
// fixed rule, not a setting: the chat is read-only (RightsReadOnly) except in
// the default edition's Manual work mode, which is free. The other values
// remain only for the confinement code and for tests.
type ExecutionRights string

const (
	RightsNone       ExecutionRights = "none"
	RightsReadOnly   ExecutionRights = "read-only"
	RightsSmallTasks ExecutionRights = "small-tasks"
)

// AcceptanceMode identifies who authorizes task acceptance and plan closure.
type AcceptanceMode string

const (
	AcceptMarshal         AcceptanceMode = "marshal"
	AcceptMarshalThenUser AcceptanceMode = "marshal-then-user"
	AcceptUser            AcceptanceMode = "user"
)

// WorkerMode identifies how a task's worker is run.
type WorkerMode string

const (
	Governed WorkerMode = "governed"
	Native   WorkerMode = "native"
)

// Control sets how closely the Marshal directs its workers. It governs only
// how a task is done: what is done, where, and how it is accepted always come
// from the approved plan.
type Control string

const (
	// ControlFree lets a worker choose its approach within the task's files.
	ControlFree Control = "free"
	// ControlStrict requires approved instructions for every task, which the
	// worker follows and the review holds it to.
	ControlStrict Control = "strict"
)

// WorkMode determines who drives the project workflow.
type WorkMode string

const (
	WorkModeUnset  WorkMode = ""
	WorkModeAuto   WorkMode = "auto"
	WorkModeManual WorkMode = "manual"
)

var ErrWorkModeLocked = errors.New("work mode is locked while a goal or run is active")
var ErrManualWorkModeUnavailable = errors.New("set work mode to manual to use this command")

// Settings captures the policy approved for a run.
type Settings struct {
	WorkMode           WorkMode `json:"work_mode,omitempty"`
	WorkerStallMinutes int      `json:",omitempty"`
	WorkerStallOff     bool     `json:"worker_stall_off,omitempty"`
	// ManualBuildMinutes bounds one Manual build attempt (the worker's time
	// on one task). Zero is the default; see EffectiveManualBuildMinutes.
	ManualBuildMinutes int `json:"manual_build_minutes,omitempty"`
	// Older projects stored ExecutionRights, UltraConcurrency and a review
	// policy finalModel. They are not settings any more: those keys are ignored
	// when settings load (the decoder skips unknown keys).
	AcceptanceMode AcceptanceMode
	ReworkLimit    int
	// Budget is a legacy stored value, ignored (see Ceiling).
	Budget Budget `json:",omitempty"`
	// Control is empty in settings stored before it existed; that reads as
	// ControlFree.
	Control Control `json:",omitempty"`
	// ReviewPolicy is empty in legacy settings; empty fields read as the
	// shipped defaults.
	ReviewPolicy ReviewPolicy `json:",omitempty"`
	// ReviewProvider selects the provider for the next hand-in review.
	ReviewProvider string `json:"review_provider,omitempty"`
	// DisabledProviders is a comma-separated list of canonical provider IDs
	// excluded from worker admission. Empty leaves every provider enabled.
	DisabledProviders   string `json:"disabled_providers,omitempty"`
	WorkerAllowCommands string `json:"worker_allow_commands,omitempty"`
	WorkerReadDirs      string `json:"worker_read_dirs,omitempty"`
	// WorkerTestCommand is the optional test prefix for Manual workers.
	WorkerTestCommand string `json:"worker_test_command,omitempty"`
	concurrencySettings
	failoverSettings
	runtimeLimitSettings
	marshalChatChoice
	workerDefaultSettings
}

// CanonicalProviderID normalizes provider names and aliases.
func CanonicalProviderID(name string) string {
	id := strings.ToLower(strings.TrimSpace(name))
	if id == "antigravity" {
		return "agy"
	}
	return id
}

// WorkerStallDisabled reports whether the worker stall watchdog was explicitly disabled.
func (s Settings) WorkerStallDisabled() bool {
	return s.WorkerStallOff
}

// EffectiveWorkerStallMinutes returns the active stall window in minutes.
// Zero means the watchdog is disabled; absent legacy values default to 15.
func (s Settings) EffectiveWorkerStallMinutes() int {
	if s.WorkerStallOff {
		return 0
	}
	if s.WorkerStallMinutes > 0 {
		return s.WorkerStallMinutes
	}
	return 15
}

// DefaultManualBuildMinutes is the time one Manual build attempt may take.
const DefaultManualBuildMinutes = 60

// MaxManualBuildMinutes bounds the owner's Manual build limit (24 hours).
const MaxManualBuildMinutes = 1440

// EffectiveManualBuildMinutes returns the owner's Manual build limit, or
// zero when none is set (the runtime default then applies).
func (s Settings) EffectiveManualBuildMinutes() int {
	return min(max(s.ManualBuildMinutes, 0), MaxManualBuildMinutes)
}

// DisabledProviderList parses the comma-separated DisabledProviders setting.
func (s Settings) DisabledProviderList() []string {
	if strings.TrimSpace(s.DisabledProviders) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(s.DisabledProviders, ",") {
		if id := CanonicalProviderID(part); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// ProviderEnabled reports whether provider is eligible for worker admission.
func (s Settings) ProviderEnabled(provider string) bool {
	id := CanonicalProviderID(provider)
	for _, disabled := range s.DisabledProviderList() {
		if disabled == id {
			return false
		}
	}
	return true
}

// SetProviderEnabled enables or disables a known provider for worker admission.
func (s *Settings) SetProviderEnabled(provider string, enabled bool) error {
	id := CanonicalProviderID(provider)
	switch id {
	case "codex", "claude", "agy", "opencode":
	default:
		return fmt.Errorf("unknown provider %q", provider)
	}
	seen := map[string]bool{}
	var next []string
	for _, cp := range s.DisabledProviderList() {
		if cp == id || seen[cp] {
			continue
		}
		seen[cp] = true
		next = append(next, cp)
	}
	if !enabled {
		next = append(next, id)
	}
	slices.Sort(next)
	s.DisabledProviders = strings.Join(next, ",")
	return nil
}

// DefaultSettings returns the Marshal role's agreed defaults.
func DefaultSettings() Settings {
	s := buildDefaultSettings()
	s.ReviewProvider = "any"
	return s
}

// EffectiveReviewProvider resolves settings saved before review routing.
func (s Settings) EffectiveReviewProvider() string {
	if s.ReviewProvider == "" {
		return "any"
	}
	return s.ReviewProvider
}

// EffectiveControl is the control level in force, reading an unset one as free.
func (s Settings) EffectiveControl() Control {
	if s.Control == "" {
		return ControlFree
	}
	return s.Control
}

// EffectiveWorkMode gives legacy and unconfigured projects the Auto workflow.
func (s Settings) EffectiveWorkMode() WorkMode {
	if s.WorkMode == WorkModeUnset {
		return WorkModeAuto
	}
	return s.WorkMode
}

// Validate rejects invalid settings.
func (s Settings) Validate() error {
	switch s.EffectiveReviewProvider() {
	case "any", "codex", "claude", "opencode", "agy":
	default:
		return fmt.Errorf("invalid review provider %q", s.ReviewProvider)
	}
	if mode := s.EffectiveWorkMode(); mode != WorkModeAuto && mode != WorkModeManual {
		return errors.New("invalid work mode")
	}
	if s.AcceptanceMode != AcceptMarshal && s.AcceptanceMode != AcceptMarshalThenUser && s.AcceptanceMode != AcceptUser {
		return errors.New("invalid acceptance mode")
	}
	if s.ReworkLimit < 0 {
		return errors.New("invalid settings limit")
	}
	if s.WorkerStallMinutes < 0 {
		return errors.New("invalid worker stall window")
	}
	if s.ManualBuildMinutes < 0 || s.ManualBuildMinutes > MaxManualBuildMinutes {
		return errors.New("invalid Manual build limit")
	}
	if err := s.validateConcurrencySettings(); err != nil {
		return err
	}
	if c := s.EffectiveControl(); c != ControlFree && c != ControlStrict {
		return errors.New("invalid control level")
	}
	if err := s.validateFailoverSettings(); err != nil {
		return err
	}
	if err := s.validateDisabledProviders(); err != nil {
		return err
	}
	if err := s.validateRuntimeLimitSettings(); err != nil {
		return err
	}
	if err := s.ReviewPolicy.Validate(); err != nil {
		return err
	}
	return nil
}

func (s Settings) validateDisabledProviders() error {
	if s.DisabledProviders != "" && len(s.DisabledProviderList()) == 0 {
		return errors.New("disabled providers cannot be blank")
	}
	seen := map[string]bool{}
	for _, id := range s.DisabledProviderList() {
		if !providerspec.IsWorker(id) {
			return fmt.Errorf("invalid disabled provider: %s", id)
		}
		if seen[id] {
			return fmt.Errorf("duplicate disabled provider: %s", id)
		}
		seen[id] = true
	}
	return nil
}

// RunState records the current phase of a Marshal run.
type RunState string

const (
	Drafting     RunState = "drafting"
	Approved     RunState = "approved"
	Dispatching  RunState = "dispatching"
	Reviewing    RunState = "reviewing"
	Merging      RunState = "merging"
	Verifying    RunState = "verifying"
	Closed       RunState = "closed"
	AwaitingUser RunState = "awaiting_user"
)

// TaskState records a task's progress through review and integration.
type TaskState string

const (
	Queued     TaskState = "queued"
	Dispatched TaskState = "dispatched"
	HandedIn   TaskState = "handed_in"
	Accepted   TaskState = "accepted"
	Returned   TaskState = "returned"
	Reassigned TaskState = "reassigned"
	Escalated  TaskState = "escalated"
	Merged     TaskState = "merged"
	Cancelled  TaskState = "cancelled"
)

// Queued work may be held or rerouted before launch. Interrupted dispatches
// may be requeued after a pause or approval wait, or escalated/rerouted when
// their worker cannot continue. A returned attempt may be requeued while its
// failed evidence is archived. These moves preserve saved execution lanes.
// Merge conflicts apply the same rework limits to accepted work as reviews.
var taskMoves = map[TaskState][]TaskState{
	Queued:     {Dispatched, Escalated, Reassigned},                 // Assigned, held, or routed before launch.
	Dispatched: {HandedIn, Returned, Queued, Escalated, Reassigned}, // Work arrives, waits, or needs another worker.
	HandedIn:   {Accepted, Returned, Reassigned, Escalated},         // Review decides the hand-in's next step.
	Accepted:   {Merged, Returned, Reassigned, Escalated},           // Merge succeeds or conflict follows the rework policy.
	Returned:   {Dispatched, Reassigned, Escalated, Queued},         // Retry, park, change worker, or escalate.
	Reassigned: {Dispatched, Escalated, Cancelled},                  // The new worker starts, or the owner drops the task at its rework pause.
	Escalated:  {Returned, Reassigned, Cancelled},                   // Operator can retry, reassign or cancel.
	Merged:     {},                                                  // Integrated work is final for this task.
	Cancelled:  {},                                                  // Cancelled task ends work.
}

// TransitionTask rejects moves outside the task lifecycle.
func TransitionTask(from, to TaskState) error {
	if !slices.Contains(taskMoves[from], to) {
		return fmt.Errorf("invalid task transition %s -> %s", from, to)
	}
	return nil
}

// Check maps an approved executable command to the criteria it proves.
type Check struct {
	Command  string
	Criteria []string
	// MarshalWritten marks a command the Marshal wrote itself (its plan, or an
	// order or edit it proposed). A command the owner set stays unmarked. It
	// only drives a hint on the task card and never refuses anything.
	MarshalWritten bool `json:",omitempty"`
}

// Task binds an approved plan task to its worker, branch, and checks.
// ImportedResult pins a finished CLI task for review without running it again.
type ImportedResult struct {
	TaskID       string
	Revision     int64
	BaseCommit   string
	ResultCommit string
}

type TaskType string

const (
	TaskChange       TaskType = "change"
	TaskInspection   TaskType = "inspection"
	TaskVerification TaskType = "verification"
)

func (t Task) EffectiveType() TaskType {
	if t.Type == "" {
		return TaskChange
	}
	return t.Type
}

// WorkerSelection retains import-time routing observations. Empty models mean
// unknown, never an inferred CLI default. The selected worker is Task.Worker.
type WorkerSelection struct {
	RequestedWorker string
	RequestedModel  string `json:",omitempty"`
	SelectedModel   string `json:",omitempty"`
	Reason          string
}

type Task struct {
	PlanCheckRecheck bool `json:",omitempty"`
	// OwnerDropped records an explicit scope withdrawal, distinct from a cancellation awaiting amendment.
	OwnerDropped bool `json:",omitempty"`

	// CarriedResult identifies a merge retained from an earlier plan revision.
	CarriedResult          bool     `json:",omitempty"`
	CarriedCanonicalTaskID string   `json:",omitempty"`
	PriorMergedResults     []string `json:",omitempty"`
	ExecutionTier          Tier     `json:",omitempty"`
	ArchitectureContext    string   `json:",omitempty"`
	// OwnerReworkRequirements are owner-requested corrections within the approved task scope.
	OwnerReworkRequirements []string `json:",omitempty"`
	failoverTask
	WorkerSelection  *WorkerSelection `json:",omitempty"`
	WorkerChoice     *WorkerChoice    `json:",omitempty"`
	Type             TaskType         `json:",omitempty"`
	HoneypotScanID   string           `json:",omitempty"`
	HoneypotRequired bool             `json:",omitempty"`
	ImportedResult   *ImportedResult  `json:",omitempty"`
	PlanTaskID       string
	Title            string
	ParentID         string
	Worker           string
	Mode             WorkerMode
	Branch           string
	BaseCommit       string
	ResultCommit     string
	// ReviewWait records why a requested review of this hand-in could not start.
	ReviewWait *ReviewWait `json:",omitempty"`
	// LimitAsk is the open question about a provider or model without limit.
	LimitAsk *LimitAsk `json:",omitempty"`
	// WaitForTask is an observed prerequisite of a returned hand-in.
	// Approved plan dependencies remain in DependsOn.
	WaitForTask       string `json:",omitempty"`
	DependencyReturns int    `json:",omitempty"`
	// OwnerWorker is the provider the owner gave this task with a
	// reassignment; "" when the owner chose none. While it names Worker,
	// MARSHAL never moves the task to another provider on its own: the task
	// builds on it or the build is refused with the reason and the choices.
	// A plan amendment and a task list saved again carry it over. A run
	// saved before this field existed loads without it; the runtime then
	// restores it from the operator's recorded reassignment when it reads
	// the run (the run's decisions hold that record).
	OwnerWorker string `json:",omitempty"`
	// FailedAttemptCommit is observed by the runtime after an attempt fails
	// before hand-in. It is recovery identity, never completion evidence.
	FailedAttemptCommit string `json:",omitempty"`
	// HandInNote says what the latest hand-in lacks that its state does not
	// show: a command the worker was refused, no changes, or a required
	// check the worker never ran. Empty for a plain hand-in; cleared when the
	// task is dispatched again.
	HandInNote string `json:",omitempty"`
	// BuildFailure is the masked first error line of Marshal's own
	// `go build ./...` gate on the hand-in whose commit is BuildFailureCommit.
	// It binds only that commit: a newer hand-in sets or clears it again.
	BuildFailure       string `json:",omitempty"`
	BuildFailureCommit string `json:",omitempty"`
	// BuildGateCommit is the hand-in commit the gate reached a verdict on
	// (it compiles, it does not, or the project did not build before the
	// task either). Empty or another commit means no verdict is recorded.
	BuildGateCommit string `json:",omitempty"`
	// BuildNote is a line that does not refuse the merge ("could not check
	// that it compiles: ..." or "the project did not build before this task
	// either"); it binds only BuildNoteCommit.
	BuildNote       string `json:",omitempty"`
	BuildNoteCommit string `json:",omitempty"`
	// BuildJudgedCommit is the hand-in commit Marshal really built (its go
	// build ran and was judged: it compiled, or it did not). It is empty for a
	// project that is not a Go project and for a build that could not be
	// checked, so a "compiles" line is never shown for work nothing compiled.
	BuildJudgedCommit string `json:",omitempty"`
	// OwnerCheckCommand is the check the owner set after the build, run by
	// Marshal on the result commit OwnerCheckCommit. OwnerCheckState is
	// OwnerCheckRunning, OwnerCheckPassed or OwnerCheckFailed; OwnerCheckLine
	// is the masked first line of a failure or of why it could not run.
	OwnerCheckCommand string `json:",omitempty"`
	OwnerCheckCommit  string `json:",omitempty"`
	MergeCheckSkipped bool   `json:",omitempty"`
	// MergeChecksNotRun says which checks could not run at the merge and why.
	MergeChecksNotRun []string `json:",omitempty"`
	OwnerCheckState   string   `json:",omitempty"`
	OwnerCheckLine    string   `json:",omitempty"`
	State             TaskState
	ReturnsByAgent    map[string]int
	Checks            []Check
	Files             []string
	// OpenScope marks a default-edition Manual order given without files:
	// its hand-in may change any project file, new ones too, except the
	// names OpenScopeExcluded keeps out. Files then lists the project's
	// top-level names for the record only.
	OpenScope bool `json:",omitempty"`
	Criteria  []string
	DependsOn []string
	// Components are the accepted-architecture part IDs the task builds;
	// the owner's builder choice for those parts selects its worker.
	Components          []string `json:",omitempty"`
	EvidenceAttemptBase int      `json:",omitempty"`
	// InterruptedRetry is cleared when the replacement worker is dispatched.
	InterruptedRetry model.WorkerInterruption `json:",omitempty"`
	// KeptWork is the worktree of a default-edition Manual build that ran
	// out of time with unfinished work in it. The next build of the task
	// continues there, on the same branch and base, instead of starting a
	// fresh worktree.
	KeptWork string `json:",omitempty"`
	// RebuildSeed keeps the last hand-in available if a rebuild stops before
	// handing in a replacement.
	RebuildSeed *RebuildSeed `json:",omitempty"`
	// OwnerWork is what the owner did in a worker's folder after taking the task
	// over. Every later attempt starts with it, until the task is merged.
	OwnerWork *OwnerWork `json:",omitempty"`
	// OwnerRebuildPending carries an owner order until its launch is recorded.
	OwnerRebuildPending bool `json:",omitempty"`
	// Instructions and ExpectedOutput are copied from the approved plan task;
	// the worker's brief carries them.
	Instructions string `json:",omitempty"`
	// Control is the per-task control level from the approved plan. Empty reads
	// as free; a strict run makes every task strict (see Run.TaskControl).
	Control               Control `json:",omitempty"`
	ExpectedOutput        string  `json:",omitempty"`
	EscalationReason      string  `json:",omitempty"`
	EscalationCode        string  `json:",omitempty"`
	AutomaticFreshRetries int     `json:",omitempty"`
	OwnerRetryCredit      bool    `json:",omitempty"`
	// CutOffStarts counts the starts in a row that Marshal's own end cut off
	// before the task's worker ran. They use up no automatic retry; at
	// CutOffStartLimit the task waits for the owner.
	CutOffStarts        int `json:",omitempty"`
	FreshSessionRetries int `json:",omitempty"`
	// LimitRecoveries counts the times the runtime itself took this task on
	// again after an out-of-limit pause (moved it to a provider with room or
	// waited for the reset). It is held to the same bound as automatic fresh
	// retries; past it the pause is the owner's.
	LimitRecoveries int `json:",omitempty"`
	// HandInChecksOmitted carries the Manual build's check choice while its
	// hand-in is waiting to be recorded.
	HandInChecksOmitted bool `json:",omitempty"`
	// Exact pending Process 05 continuation; private builds validate its
	// canonical approval receipt before returning this task to dispatch.
	Process05WaitRunID      string `json:",omitempty"`
	Process05WaitApprovalID string `json:",omitempty"`
	// PriorRunLaneAttempts is the first lane number reserved for this run
	// when it binds an approved plan that already has execution lanes.
	PriorRunLaneAttempts int `json:",omitempty"`
	// QuarantinedRef records the preserved ref holding output from an
	// already-started attempt whose base became stale before acceptance.
	QuarantinedRef string `json:",omitempty"`
	// StaleProcessExitUnverified holds worker capacity while an already-started
	// attempt on a stale base has not yet reached verified exit.
	StaleProcessExitUnverified bool `json:",omitempty"`
	// LaunchKey names the supervised launch of the current attempt. Recovery
	// reuses it and never mints a new one for an unclear launch.
	LaunchKey string `json:",omitempty"`
	// ReviewDisagreement is the latest hand-in on which the Marshal and the
	// independent reviewer reached different verdicts.
	ReviewDisagreement *ReviewDisagreement `json:",omitempty"`
}

// ReviewDisagreement keeps both verdicts of a hand-in the two reviewers
// disagreed on. Key groups materially equivalent conflicts: the same task,
// reviewer roles, verdict direction and failing criteria. Count is how many
// of the task's attempts reached that same conflict.
type ReviewDisagreement struct {
	Key                 string
	Count               int
	Attempt             int
	MarshalReviewer     string
	MarshalVerdict      Verdict
	MarshalReasons      []string `json:",omitempty"`
	IndependentReviewer string
	IndependentVerdict  Verdict
	IndependentReasons  []string `json:",omitempty"`
	FailingCriteria     []string `json:",omitempty"`
}

// CloseAuthorization records the user's digest-bound standing consent to close.
type CloseAuthorization struct {
	Repository, BaseCommit, TargetRef string
	User                              string
	ApprovalScopeDigest               string
	Voided                            bool
}

// Pause records why execution stopped and how the operator may resolve it.
type Pause struct {
	RefusedPoints []string `json:",omitempty"`
	RefusedHead   string   `json:",omitempty"`
	BrokenChecks  []string `json:",omitempty"`
	Reason        string
	Resolutions   []string
	ResumeState   RunState
	Code          string      `json:",omitempty"`
	Action        PauseAction `json:",omitempty"`
	TaskID        string      `json:",omitempty"` // the plan task id Action names
	Detail        string      `json:",omitempty"` // technical cause for the log and inspector
	// Kind names a pause the Board handles specially; "quota" is the
	// all-providers-at-limit pause whose card offers resume-when-available.
	Kind string `json:",omitempty"`
	// Until is the earliest a provider limit is expected to free up, for a
	// "quota" pause; zero when unknown.
	Until time.Time `json:",omitempty"`
	// NoticeID is the stable event ID of the run notice announcing this
	// pause. It is saved with the pause, so a notice that failed to record
	// is recorded again on restart and a re-saved pause never repeats it.
	NoticeID            string `json:",omitempty"`
	UnidentifiedChecker string `json:",omitempty"`
	// ArchitectureNAReview identifies the review containing N/A assessments
	// the owner may accept. Acceptance does not qualify the review for delivery.
	ArchitectureNAReview   string `json:",omitempty"`
	ArchitectureNAAccepted bool   `json:",omitempty"`
	// Limit is the byte cap behind a "limit_exceeded" pause: what reached
	// it, the sizes and the supported split or inspection.
	Limit *model.Limit `json:",omitempty"`
}

// PauseAction is what moves a paused run on. The Board's Enter key and the
// Marshal read it; people read Reason and Resolutions.
type PauseAction string

const (
	PauseResume    PauseAction = "resume"     // /marshal resume
	PauseRetryTask PauseAction = "retry_task" // /marshal retry <TaskID>, then /marshal resume
	PauseUsePlan   PauseAction = "use_plan"   // a new approved plan, then /marshal use-plan
)

// Pause and escalation codes name the cause for machines. Text may change; codes may not.
const (
	CodeLaneAdmission = "lane_admission"
	// CodeBudget and CodeWallTime are never produced now: Marshal has no budget
	// and no per-goal wall-time pause. The codes stay so a run saved while paused
	// on one of them still opens and can be continued.
	CodeBudget                = "budget"
	CodeWallTime              = "wall-time"
	CodeRetriesUsed           = "retries-used"
	CodeVerificationTimeout   = "verification-timeout"
	CodeSafetyProviderLimit   = "provider-limit"
	CodeFailedAttemptRecovery = "failed_attempt_recovery"
	CodeSecurity              = "security"
	CodeReworkLimit           = "rework_limit"
	// CodeReviewDisagreement stops automatic rework when the Marshal and the
	// independent reviewer reach the same conflicting verdicts again.
	CodeReviewDisagreement    = "review_disagreement"
	CodeTaskCancelled         = "task_cancelled"
	CodeVerificationFailed    = "verification_failed"
	CodeVerificationStopped   = "verification_stopped"
	CodeEscalated             = "escalated"
	CodeRunStalled            = "run_stalled"
	CodeExecutionPaused       = "execution_paused"
	CodeNoReassignWorker      = "no_reassign_worker"
	CodeWorkerNotGoverned     = "worker_not_governed"
	CodeInterruptedWorktree   = "interrupted_worktree"
	CodeInfraRetry            = "infra_retry"
	CodeWorkerAuth            = "worker_auth"
	CodeProviderCheck         = "provider_check" // a task stopped by the failed first-use check of its provider
	CodeProviderLimit         = "provider_limit"
	CodeProviderFailover      = "provider_failover"
	CodeProviderQuota         = "provider_quota"
	CodeFailoverInterrupted   = "provider_failover_interrupted"
	CodeGovernedHarness       = "governed_harness"
	CodeOperatorIntervention  = "operator_intervention"
	CodeInterruptedOperation  = "interrupted_operation"
	CodeOperationRecovery     = "operation_recovery"
	CodeApprovalWait          = "approval_wait"
	CodeRuntimeIncompatible   = "runtime_incompatible"
	CodeGovernedRework        = "governed_rework"
	CodePlanCheckFix          = "plan_check_fix"
	CodeOwnerChange           = "owner_change" // the owner changed the plan of a run with merged or finished work
	CodeQuarantine            = "quarantine"
	CodeSuspension            = "suspension"
	CodeHoneypot              = "honeypot"
	CodeGoverningFilesChanged = "governing_files_changed"
	// CodeGitIdentity stops dispatch where Git has no user.name or
	// user.email, so a worker's result could not be committed.
	CodeGitIdentity = "git_identity"
	// CodeHandInNotRecorded stops a task whose worker finished but whose
	// hand-in MARSHAL could not record; re-running the worker cannot help.
	CodeHandInNotRecorded = "hand_in_not_recorded"
	// CodeStaleBase stops launch or recovery when the approved delivery base,
	// private integration head, or merged dependency heads are stale or unproven.
	CodeStaleBase = "stale_base"

	// A stage of the run failed for a reason a retry may clear: the
	// attempt is kept and the run waits for the person to resume it.
	CodeReviewFailed    = "review_failed"
	CodeDispatchFailed  = "dispatch_failed"
	CodeMergeFailed     = "merge_failed"
	CodeCommandsBlocked = "commands_blocked"

	// CodeLimitExceeded stops a step whose input cannot fit one of the
	// runtime's byte caps even after optional material is dropped. The
	// same input would not fit again, so the pause names a split instead.
	CodeLimitExceeded = "limit_exceeded"
)

type RebuildSeed struct {
	BaseCommit, ResultCommit string
}

// OwnerWork is the change from BaseCommit to Commit. Commit is empty until the
// first attempt after the take-over is dispatched.
type OwnerWork struct {
	BaseCommit, Commit string        `json:",omitempty"`
	Folders            []OwnerFolder `json:",omitempty"`
	// LeftOut says which of these files the latest hand-in does not have, and
	// where they are kept. Empty when it has them all.
	LeftOut string `json:",omitempty"`
}

// OwnerFolder is a folder the owner has taken over, the commit its attempt
// started from, and the commit that holds the folder as it was last saved.
type OwnerFolder struct {
	Path, BaseCommit string
	Commit           string `json:",omitempty"`
}

// LaunchBasePin records the observed delivery ref, private integration head,
// admitted attempt base, and exact merged dependency heads at launch admission.
type LaunchBasePin struct {
	Repository              string            `json:",omitempty"`
	DeliveryRef             string            `json:",omitempty"`
	DeliveryCommit          string            `json:",omitempty"`
	ApprovedBaseCommit      string            `json:",omitempty"`
	IntegrationRef          string            `json:",omitempty"`
	IntegrationHead         string            `json:",omitempty"`
	AdmittedBaseCommit      string            `json:",omitempty"`
	MergedDependencyHeads   map[string]string `json:",omitempty"`
	DisjointAdvanceAdmitted bool              `json:",omitempty"`
	RebuildWorkspace        bool              `json:",omitempty"`
	ProcessStarted          bool              `json:",omitempty"`
}

// LifecycleOperation is written before an external effect. Its completion
// snapshot and audit event commit in the same transaction.
type LifecycleOperation struct {
	ID, Kind, TaskID, Dir, Before, After, Target string
	Authorized                                   bool           `json:",omitempty"`
	LaunchBase                                   *LaunchBasePin `json:",omitempty"`
	Next                                         *Run           `json:",omitempty"`
	Event                                        events.Event
	HandIn                                       *HandIn `json:",omitempty"`
	Attempt                                      int
	// DeliveryKind, ReceiptID and ReceiptDigest bind a close to the proof
	// it was authorized on. Empty is the full canonical proof.
	DeliveryKind  string `json:",omitempty"`
	ReceiptID     string `json:",omitempty"`
	ReceiptDigest string `json:",omitempty"`
	// Merge binds a merge to the inputs it was staged from and the exact
	// candidate it publishes. Empty is a merge journaled by an earlier build.
	Merge *MergeIntent `json:",omitempty"`
}

// MergeIntent is a merge's durable binding. The candidate commit is staged
// on a private ref before the intent is written, so the integration checkout
// is untouched until the intent exists, and only the exact candidate is ever
// published.
type MergeIntent struct {
	Run, Task string
	Attempt   int
	// PlanDigest is the approved scope; FenceRevision is the run revision the
	// intent was written over.
	PlanDigest    string
	FenceRevision int64
	// ExpectedHead is the integration head before the merge; AttemptBase is
	// the base the accepted attempt was built on; Result is its commit.
	ExpectedHead, AttemptBase, Result string
	DependencyHeads                   map[string]string `json:",omitempty"`
	ApprovedChecksDigest              string
	AcceptedEvidenceDigest            string
	ReviewNotes                       []string `json:",omitempty"`
	// Candidate, CandidateTree and StagingRef name the staged merge commit;
	// Worktree and CommonDir name the authoritative integration checkout.
	Candidate, CandidateTree, StagingRef string
	Worktree, CommonDir                  string
	// OwnerChecked is set only by an explicit Manual merge of a hand-in
	// whose own check passed. It binds recovery to that authority.
	OwnerChecked bool `json:",omitempty"`
	// OwnerAccepted: the hand-in was accepted by this merge order alone. A
	// merge that ends before it moved anything takes the acceptance back.
	OwnerAccepted bool `json:",omitempty"`
	CheckSkipped  bool `json:",omitempty"`
	// ChecksRun: the task's checks were run again on the candidate.
	ChecksRun bool `json:",omitempty"`
	// ChecksNotRun says, one line a check, which checks could not run at the
	// merge and why.
	ChecksNotRun []string `json:",omitempty"`
	// Revalidated is set when the head advanced past the attempt's base and
	// the approved checks and any required review ran again on the candidate.
	Revalidated bool `json:",omitempty"`
	// ThreeWay is set when the task was merged three-way onto an integration
	// head that had moved past its base, with no Git conflict. ThreeWayBuilt
	// is set when the merged result then passed both edition builds (a project
	// without a go.mod has none to run).
	ThreeWay      bool `json:",omitempty"`
	ThreeWayBuilt bool `json:",omitempty"`
	// ArchitectureContract is the digest of the accepted architecture the
	// candidate was checked against, and ArchitectureReceipt the digest of
	// that check (contract, run base, candidate tree and its result). Empty
	// is an intent with no architecture check: no accepted architecture, a
	// Manual run, an edition without one, or an earlier build.
	ArchitectureContract string `json:",omitempty"`
	ArchitectureReceipt  string `json:",omitempty"`
}

// RuntimeCompatibility records observed runtime provenance independently of proof.
type RuntimeCompatibility struct {
	// Zero denotes an unversioned historical run, not an inferred protocol.
	ProtocolVersion int
	CreatedRuntime  string `json:",omitempty"`
	ObservedRuntime string `json:",omitempty"`
	Disposition     string
}

// Run binds plan approval, settings, tasks, and close authority.
// RunCommand retains an immutable request and its durable outcome.
type RunCommand struct {
	FreshSession                                           bool `json:",omitempty"`
	SelfApproved                                           bool `json:",omitempty"`
	ID, Actor, GrantID, AuthorityProject, Resource, Digest string
	Operation, TaskID, Worker, Reason                      string
	Revision                                               int64
	PlanID                                                 string
	PlanVersion                                            int64
	ScopeDigest, TaskDigest, Purpose                       string
	State, Detail                                          string
	Source                                                 string `json:",omitempty"`
}

// ArchitectureContinuing is the live progress published during an owner-accepted revision.
const ArchitectureContinuing = "Architecture accepted · continuing"

// ArchitectureAcceptProgress prefixes the live delivery wait for owner acceptance.
const ArchitectureAcceptProgress = "Review and Accept revision "

const FinalFixLimit = 2
const FinalFixOrder = "Fix the final check points"

type Run struct {
	FinalFixRound          int     `json:",omitempty"`
	FinalFixTask           string  `json:",omitempty"`
	FinalFixHead           string  `json:",omitempty"`
	FinalFixWidened        bool    `json:",omitempty"`
	RetryChecker           string  `json:",omitempty"`
	OwnerDeliveryException string  `json:",omitempty"`
	DeferredSafetyPauses   []Pause `json:",omitempty"`
	// ArchitectureProgress is published by an active Auto execution while
	// delivery waits for the architecture. It is not written to the run store.
	ArchitectureProgress   string                `json:",omitempty"`
	Commands               []RunCommand          `json:",omitempty"`
	CommandFence           string                `json:",omitempty"`
	ExecutionID            string                `json:",omitempty"`
	Compatibility          *RuntimeCompatibility `json:",omitempty"`
	GoverningDigest        string                `json:",omitempty"`
	Repository, TargetRef  string
	Operation              *LifecycleOperation `json:",omitempty"`
	Pause                  *Pause              `json:",omitempty"`
	AmendmentPendingResume bool                `json:",omitempty"`
	PendingAmendment       *PausedPlanDraft    `json:",omitempty"`
	TaskArtifactRevision   int64               `json:",omitempty"`
	ArtifactRevision       int64               `json:",omitempty"`
	PlanID                 string
	Process05Bound         bool
	Process05Parallel      bool `json:"process05_parallel,omitempty"`
	PlanVersion            int64
	ApprovalScopeDigest    string
	BaseCommit             string
	Tier                   Tier `json:",omitempty"` // legacy run record
	Settings               Settings
	GoalBinding            string
	Budget                 Budget // legacy stored value, ignored (see Ceiling)
	Tasks                  []Task
	State                  RunState
	CloseAuthorization     *CloseAuthorization
	// Pack is the plan as the person read it before approving; runs drafted
	// without one, such as headless drafts, leave it nil.
	Pack *PlanPack `json:",omitempty"`
	// Slots are the worker reservations of supervised launches, kept until
	// the worker's exit is proved and its result committed.
	Slots []WorkerSlot `json:",omitempty"`
	// ReviewPolicy captures the policy snapshot bound to this run before
	// approval. Legacy runs omit it and read as shipped defaults.
	ReviewPolicy *ReviewPolicySnapshot `json:",omitempty"`
	// DesignReview holds the draft-digest-bound independent design critique
	// receipt for the current draft, invalidated on material amendment.
	DesignReview *DesignReviewReceipt `json:",omitempty"`
	// ChecksOnly is the current checks-only receipt of a run whose owner
	// opted out of the final independent model check. Any amendment clears
	// it; a close always takes a fresh one.
	ChecksOnly *verification.ChecksOnlyReceipt `json:",omitempty"`
	// DeliveryKind names how a closed run was proven before delivery.
	// Empty is the full canonical proof.
	DeliveryKind string `json:",omitempty"`
	// Undelivered is where the work is of a run the owner closed without
	// delivery. Runs closed by older versions omit it.
	Undelivered *UndeliveredWork `json:",omitempty"`
	// FinalCheckSkipped distinguishes a successful exit from full execution.
	FinalCheckSkipped bool `json:",omitempty"`
	// FinalChecksNotRun says, one line a check, which integrated checks could
	// not run and why. FinalCheckSkipped is set with it.
	FinalChecksNotRun []string `json:",omitempty"`
	// FinalCheckCommit is the delivered commit of a closed Auto run whose
	// final check passed on exactly that commit with nothing left out. Empty
	// for a run closed without delivery, delivered on the owner's exception
	// or on checks alone, and for runs stored by older versions.
	FinalCheckCommit string `json:",omitempty"`
	// ManualVerificationCommit binds an eligible final check to its head.
	ManualVerificationCommit string `json:",omitempty"`
	// DeliveredOverCheck says how the final check had ended when the owner of
	// a Manual run delivered it without a pass.
	DeliveredOverCheck *FinalCheckOverride `json:",omitempty"`
	// LimitAsk is that question for the final check of a Manual run.
	LimitAsk *LimitAsk `json:",omitempty"`
}

// PausedPlanDraft keeps the proposed scope and the source of existing tasks
// while approval is pending.
type PausedPlanDraft struct {
	SourcePlanVersion int64
	Tasks             []Task
}

// PlanReviewTasks returns the proposal shown in plan and design review.
func (run Run) PlanReviewTasks() []Task {
	if run.PendingAmendment != nil {
		return run.PendingAmendment.Tasks
	}
	return run.Tasks
}

// HasPlanCheckRecheck reports whether a kept hand-in has revised checks to run.
func (run Run) HasPlanCheckRecheck() bool {
	return slices.ContainsFunc(run.Tasks, func(t Task) bool { return t.PlanCheckRecheck })
}

// StandaloneManual reports whether the run came from a Manual order in the
// default edition and has no approved Process 05 plan binding.
func (r Run) StandaloneManual() bool {
	return ManualSafeguardsOptional && r.Settings.EffectiveWorkMode() == WorkModeManual && !r.Process05Bound
}

// PlanPack is what the Marshal gathered from the person, written as
// Markdown: the requirements, the task index and one note per task. The
// approval digest binds it, and every worker's brief carries the parts that
// concern its task.
type PlanPack struct {
	Requirements string
	Index        string
	// Tasks maps a plan task ID to that task's note. A task added by a later
	// amendment has none.
	Tasks  map[string]string `json:",omitempty"`
	Digest string
}

// ValidTaskControl reports whether c is a per-task control level: strict,
// free, or empty (tasks written before per-task control, read as free).
func (c Control) ValidTaskControl() bool {
	return c == "" || c == ControlFree || c == ControlStrict
}

// TaskControl is the control level in force for one task: strict when the run
// setting is strict or the task itself is strict, free otherwise. A strict run
// keeps every task strict, so per-task control can only add strictness. A
// task control that is not a known level fails closed as strict.
func (r Run) TaskControl(t Task) Control {
	if r.Settings.EffectiveControl() == ControlStrict || t.Control == ControlStrict || !t.Control.ValidTaskControl() {
		return ControlStrict
	}
	return ControlFree
}

// ValidCloseAuthorization requires current, unvoided user consent.
func (r Run) ValidCloseAuthorization() bool {
	return r.Repository != "" && r.BaseCommit != "" && r.TargetRef != "" && r.CloseAuthorization != nil && !r.CloseAuthorization.Voided && r.CloseAuthorization.User != "" && r.ApprovalScopeDigest != "" && r.CloseAuthorization.ApprovalScopeDigest == r.ApprovalScopeDigest && r.CloseAuthorization.Repository == r.Repository && r.CloseAuthorization.BaseCommit == r.BaseCommit && r.CloseAuthorization.TargetRef == r.TargetRef
}

// Verdict is a review recommendation; the gate decides acceptance.
type Verdict string

const (
	VerdictAccept   Verdict = "accept"
	VerdictReturn   Verdict = "return"
	VerdictReassign Verdict = "reassign"
	VerdictEscalate Verdict = "escalate"
)

// ReviewBlocker identifies the approved basis and evidence for a finding.
type ReviewBlocker struct {
	Kind        string
	Subject     string
	Reason      string
	EvidenceRef string
}

// Review records a reviewer's recommendation and supporting evidence.
type Review struct {
	// CheckEvidenceOnly means every objection concerns who ran an assigned
	// check or whether the worker pasted its output.
	CheckEvidenceOnly      bool              `json:",omitempty"`
	Blockers               []ReviewBlocker   `json:",omitempty"`
	Notes                  []string          `json:",omitempty"`
	BrokenCheck            string            `json:",omitempty"`
	ArchitectureVerdict    string            `json:",omitempty"`
	ArchitectureMismatches []string          `json:",omitempty"`
	CrossReviewPolicy      CrossReviewPolicy `json:",omitempty"`
	CrossReviewOmitted     bool              `json:",omitempty"`
	ConformancePolicy      ConformancePolicy `json:",omitempty"`
	ConformanceFindings    []string          `json:",omitempty"`
	ConformanceOmitted     bool              `json:",omitempty"`
	Verdict                Verdict
	Reviewer               string
	Reasons                []string
	EvidenceRefs           []string
	MissingTask            string `json:",omitempty"`
	MissingPath            string `json:",omitempty"`
	IntegrationHead        string `json:",omitempty"`
	ReviewedCommit         string `json:",omitempty"`
	// Model is the model the runtime started this review on, "" when it is
	// not known. A model's answer cannot set it; the store keeps it beside
	// the record.
	Model       string `json:"-"`
	Independent *IndependentReview
	// SessionID and FreshSession are set by the runtime, never by a
	// model's answer: the session the cross-reviewer ran in, and whether the
	// runtime started it clean. They reach the record through Independent.
	SessionID    string `json:"-"`
	FreshSession bool   `json:"-"`
}

// IndependentReview keeps every hand-in's cross-review beside the Marshal's
// recommendation for the same hand-in attempt.
type IndependentReview struct {
	Blockers               []ReviewBlocker `json:",omitempty"`
	Notes                  []string        `json:",omitempty"`
	BrokenCheck            string          `json:",omitempty"`
	ArchitectureVerdict    string          `json:",omitempty"`
	ArchitectureMismatches []string        `json:",omitempty"`
	Verdict                Verdict
	Reviewer               string
	Provider               string
	Model                  string `json:",omitempty"` // as Review.Model
	Reasons                []string
	EvidenceRefs           []string
	// SessionID is the reviewer's own session; FreshSession records that
	// the runtime started it clean, with no worker's session resumed.
	SessionID    string `json:",omitempty"`
	FreshSession bool   `json:",omitempty"`
}

// CommandRecord captures a command's observed or reported result.
type CommandRecord struct {
	// WorkerCheck identifies the approved check behind a reported wrapper.
	WorkerCheck string `json:",omitempty"`
	Command     string
	ExitCode    int
	Output      string
	// Stderr is available to the caller for diagnostic classification.
	Stderr string `json:"-"`
	// Cut says, as a structured reason and never read from Output, that a
	// check was cut off rather than finished: one of the CheckCut values.
	Cut string `json:",omitempty"`
}

// How a check run was cut off, in CommandRecord.Cut.
const (
	CheckCutTimedOut       = "timed_out"
	CheckCutOutputTooLarge = "output_too_large"
	CheckCutChangedSource  = "changed_source"
)

// CheckCouldNotRun identifies an unavailable command or execution environment.
func (r CommandRecord) CheckCouldNotRun() bool {
	switch r.ExitCode {
	case 126, 127:
		return true
	case -1:
		return !strings.Contains(r.Output, "check changed tested source or its identity")
	default:
		return false
	}
}

// CheckResult records a runtime re-run against a specific result commit.
type CheckResult struct {
	Command      string
	Criteria     []string
	Passed       bool
	ResultCommit string
	TreeDigest   string `json:",omitempty"`
}

// MatchesCheck binds a runtime result to the assigned check and tested hand-in.
func (r CheckResult) MatchesCheck(check Check, h HandIn) bool {
	return r.Command == check.Command && r.ResultCommit == h.ResultCommit &&
		r.TreeDigest == h.TreeDigest && sameSet(r.Criteria, check.Criteria)
}

// HandIn separates runtime evidence from worker claims for gate review.
type HandIn struct {
	TreeDigest          string            `json:",omitempty"`
	ConformancePolicy   ConformancePolicy `json:",omitempty"`
	ConformanceFindings []string          `json:",omitempty"`
	ConformanceOmitted  bool              `json:",omitempty"`
	BaseCommit          string
	ResultCommit        string
	Diff                string
	FilesTouched        []string
	Worker              string
	Provider            string
	Model               string
	Mode                WorkerMode
	RuntimeObserved     []CommandRecord
	WorkerReported      []CommandRecord
	CheckResults        []CheckResult
	Claims              []string
	// PermissionDenials are the commands and tools the worker's CLI refused
	// to run for it, as the CLI reported them ("Bash: go test ./...").
	PermissionDenials []string `json:",omitempty"`
	// SkippedBuildOutputs are compiled executables the worker left untracked
	// in its worktree: deleted, never recorded as part of the task's work.
	SkippedBuildOutputs []string `json:",omitempty"`
	// OwnerFilesLeftOut is OwnerWork.LeftOut of the task at this hand-in.
	OwnerFilesLeftOut string `json:",omitempty"`
	// Limits lists the parts of the hand-in kept out of it because they
	// reached a byte cap, each with a pointer to the complete evidence.
	Limits []model.Limit `json:",omitempty"`
}

// ValidateHandIn checks scope and completeness of re-run evidence, regardless of pass status.
func ValidateHandIn(task Task, h HandIn) error {
	return validateHandIn(task, h, true)
}

// ValidateHandInWithoutChecks retains result identity and scope checks when
// the owner explicitly omitted task checks in default-edition Manual mode.
func ValidateHandInWithoutChecks(task Task, h HandIn) error {
	return validateHandIn(task, h, !ManualSafeguardsOptional)
}

// ErrUnchangedChangeTask identifies an unchanged hand-in with no worker explanation.
var ErrUnchangedChangeTask = errors.New("unchanged hand-in requires a worker explanation")

// Unchanged reports whether the recorded result has no file changes from its base.
func (h HandIn) Unchanged() bool {
	return h.ResultCommit != "" && h.BaseCommit != "" &&
		(h.ResultCommit == h.BaseCommit || len(h.FilesTouched) == 0 && strings.TrimSpace(h.Diff) == "")
}

func validateHandIn(task Task, h HandIn, requireChecks bool) error {
	if task.BaseCommit != "" && h.TreeDigest == "" {
		return errors.New("missing tested tree digest")
	}
	if h.ResultCommit == "" {
		return errors.New("missing result commit")
	}
	switch task.EffectiveType() {
	case TaskChange, TaskInspection, TaskVerification:
	default:
		return errors.New("invalid task type")
	}
	if h.Unchanged() && !slices.ContainsFunc(h.Claims, func(claim string) bool { return strings.TrimSpace(claim) != "" }) {
		return ErrUnchangedChangeTask
	}
	allowed := make([]string, 0, len(task.Files))
	for _, f := range task.Files {
		if !validScopePath(strings.TrimSuffix(f, "/")) {
			return fmt.Errorf("invalid file scope: %s", f)
		}
		allowed = append(allowed, strings.TrimSuffix(f, "/"))
	}
	for _, f := range h.FilesTouched {
		if task.OpenScope {
			// An order given without files: any project file, new ones
			// too, except the excluded names at any depth.
			if !validScopePath(f) || OpenScopeExcluded(f) {
				return fmt.Errorf("out of scope file: %s; %s", f, OpenScopeHint)
			}
			continue
		}
		inScope := false
		if validScopePath(f) {
			for _, scope := range allowed {
				if f == scope || strings.HasPrefix(f, scope+"/") {
					inScope = true
					break
				}
			}
		}
		if !inScope {
			return fmt.Errorf("out of scope file: %s; %s", f, allowedScopeHint(allowed))
		}
	}
	if !requireChecks {
		return nil
	}
	for _, c := range task.Checks {
		found := false
		for _, r := range h.CheckResults {
			if r.MatchesCheck(c, h) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("missing rerun result: %s", c.Command)
		}
	}
	return nil
}

// OpenScopeHint says, in a return reason, what an order given without files
// covers and how the file it names can still be changed.
const OpenScopeHint = "an order given without files leaves MARSHAL's state and agent, tool, hook, CI and environment configuration alone; name this file in the order's files to change it"

// allowedScopeHint names the task's approved paths in a return reason, so a
// rework can move the change instead of guessing again. It is bounded so a
// task with a very wide scope still yields a short reason.
func allowedScopeHint(allowed []string) string {
	if len(allowed) == 0 {
		return "this task may change no files; revert the change"
	}
	const limit = 1024
	var b strings.Builder
	b.WriteString("this task may change only: ")
	for i, scope := range allowed {
		entry := scope
		if i > 0 {
			entry = ", " + scope
		}
		if b.Len()+len(entry) > limit {
			fmt.Fprintf(&b, " and %d more", len(allowed)-i)
			break
		}
		b.WriteString(entry)
	}
	b.WriteString("; write the result inside these paths and revert the file outside them")
	return b.String()
}

// ValidScopePath reports whether name can be a task's file scope entry.
func ValidScopePath(name string) bool { return validScopePath(name) }

// InScope reports whether a changed file f lies inside the task's file scope.
func InScope(task Task, f string) bool {
	if task.OpenScope {
		return validScopePath(f) && !OpenScopeExcluded(f)
	}
	for _, scope := range task.Files {
		scope = strings.TrimSuffix(scope, "/")
		if f == scope || strings.HasPrefix(f, scope+"/") {
			return true
		}
	}
	return false
}

// Scopes and changed paths must stay relative to the repository, with no
// parent traversal or alternate path separators.
func validScopePath(name string) bool {
	if name == "" || name == "." || path.IsAbs(name) || strings.ContainsAny(name, "\\:") || path.Clean(name) != name {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

// CriteriaMet preserves exit-based eligibility: a criterion counts unless one
// of its checks failed or is missing. A check that could not run counts against
// it only where NotRunCheckBlocks. Receipts use CriterionEvidence.
func CriteriaMet(task Task, h HandIn) (met, total int, failing []string) {

	for _, criterion := range task.Criteria {
		total++
		if criterionEvidence(task, h, criterion, false).Status == "verified" {
			met++
		} else {
			failing = append(failing, criterion)
		}
	}

	return
}

// NextAfterReturn retries the original worker through limit returns, then reassigns;
// the reassigned worker's first failure escalates to the user.
func NextAfterReturn(task Task, limit int) Verdict {
	if len(task.ReturnsByAgent) > 1 && task.ReturnsByAgent[task.Worker] > 0 {
		return VerdictEscalate
	}
	if task.ReturnsByAgent[task.Worker] > limit {
		if len(task.ReturnsByAgent) > 1 {
			return VerdictEscalate
		}
		return VerdictReassign
	}
	return VerdictReturn
}

func subset(a, b []string) bool {
	for _, x := range a {
		if !slices.Contains(b, x) {
			return false
		}
	}
	return true
}
func sameSet[S ~[]string](a, b S) bool { return len(a) == len(b) && subset(a, b) && subset(b, a) }

// CriterionResult is the shared acceptance/report aggregation for approved checks.
type CriterionResult struct {
	Status     string
	Mixed      bool
	Incomplete bool
}

func CriterionEvidence(task Task, h HandIn, criterion string) CriterionResult {
	return criterionEvidence(task, h, criterion, true)
}

func criterionEvidence(task Task, h HandIn, criterion string, report bool) CriterionResult {
	passed, failed, missing, applicable, skipped := false, false, false, false, false
	notRun := false
	for _, check := range task.Checks {
		if !slices.Contains(check.Criteria, criterion) {
			continue
		}
		applicable = true
		found := false
		for i, result := range h.CheckResults {
			if !result.MatchesCheck(check, h) {
				continue
			}
			if report && result.Passed && h.CheckSkipped(i) {
				skipped = true
				continue
			}
			if h.CheckDidNotRun(i) && (report || !NotRunCheckBlocks) {
				// It proves nothing. A report says so; the count for
				// eligibility holds nothing against the result.
				found = found || !report
				notRun = true
				passed = passed || !report
				continue
			}
			found = true
			passed = passed || result.Passed
			failed = failed || !result.Passed
		}
		missing = missing || !found
	}
	result := CriterionResult{Status: "not tested", Mixed: passed && failed, Incomplete: missing}
	switch {
	case failed:
		result.Status = "failed"
	case skipped || notRun && report:
		result.Status, result.Incomplete = "not run", true
	case missing && passed:
		result.Status = "incomplete"
	case applicable && passed:
		result.Status = "verified"
	}
	return result
}

// VerifierEvidence retains the independent session's verdict and exact input binding.
type VerifierEvidence struct {
	Reviewer  string
	Provider  string
	SessionID string
	// FreshSession is set when the runtime started the verifier's session
	// clean: no conversation, worker transcript or session was resumed.
	FreshSession bool `json:",omitempty"`
	Commit       string
	Verdict      string
	Findings     []string
	InputDigest  string
}

// DefaultProviderOrder is the fallback preference shared by every runtime role.
func DefaultProviderOrder() []string {
	order := providerspec.WorkerIDs()
	i := slices.Index(order, "codex")
	copy(order[1:i+1], order[:i])
	order[0] = "codex"
	return order
}

// TaskMoves returns a copy of the task lifecycle table TransitionTask checks.
func TaskMoves() map[TaskState][]TaskState {
	out := make(map[TaskState][]TaskState, len(taskMoves))
	for from, to := range taskMoves {
		out[from] = slices.Clone(to)
	}
	return out
}

// RollingPhase is where one rolling dispatch attempt is.
type RollingPhase string

const (
	// RollingReserved: a worker slot is committed; the launch has no receipt yet.
	RollingReserved RollingPhase = "reserved"
	// RollingRunning: the launch receipt proves the worker started.
	RollingRunning RollingPhase = "running"
	// RollingExited: the worker's exit is proved; its result is not staged yet.
	RollingExited RollingPhase = "exited"
	// RollingStaged: a verified exit and its result wait for review.
	RollingStaged RollingPhase = "staged"
	// RollingReview: the result holds a review seat.
	RollingReview RollingPhase = "review"
	// RollingDone: merged, returned or cancelled; its file scope is free.
	RollingDone RollingPhase = "done"
	// RollingQuarantined: kept for inspection; never replayed.
	RollingQuarantined RollingPhase = "quarantined"
)

// RollingAttempt is one attempt the rolling dispatcher owns, bound to the
// exact plan, lease and launch it was admitted under.
type RollingAttempt struct {
	Run             string
	Task            string
	Attempt         int
	Revision        int64
	PlanDigest      string
	LeaseGeneration int64
	LaunchKey       string
	Base            string
	DependencyHeads map[string]string `json:",omitempty"`
	Provider        string
	Files           []string `json:",omitempty"`
	// Reservation reports that the attempt holds a worker slot.
	Reservation bool
	Phase       RollingPhase
	// AwaitingApproval parks the attempt on an approval. With a live worker
	// the approval keeps its slot; after a verified exit it holds none.
	AwaitingApproval bool `json:",omitempty"`
	// ProcessReceipt names the launch receipt that proved the start.
	ProcessReceipt string `json:",omitempty"`
	// ResultReceipt is the staged result adopted for this attempt.
	ResultReceipt *StagedExit `json:",omitempty"`
	Outcome       TaskState   `json:",omitempty"`
	Reason        string      `json:",omitempty"`
}

// ScopeHeld reports whether the attempt still fences its file scope: until
// merge, return or cancel, and while quarantined for inspection.
func (a RollingAttempt) ScopeHeld() bool { return a.Phase != RollingDone }

// IntegrationReusedHead reports when a task was already in the integration
// history. The task still completes and can satisfy dependencies.
func IntegrationReusedHead(e events.Event) bool {
	candidate, _ := e.Data["candidate"].(string)
	expected, _ := e.Data["expected_head"].(string)
	return e.Type == events.EventTypeMarshalTaskMerged && expected != "" && candidate == expected
}

func (r Run) FinalCheckRefused() bool {
	return r.State == AwaitingUser && r.Pause != nil && r.Pause.Code == CodeVerificationFailed && r.Pause.ResumeState == Verifying && len(r.Pause.RefusedPoints) > 0
}

// FinalFixStopped identifies only the unfinished repair of a refused head.
// Its unmerged result is never part of an owner delivery.
func (r Run) FinalFixStopped() bool {
	if r.FinalFixTask != "" && r.FinalFixHead != "" {
		for _, t := range r.Tasks {
			if t.PlanTaskID == r.FinalFixTask {
				return t.State == Reassigned || t.State == Escalated && t.EscalationCode == CodeReworkLimit
			}
		}
	}
	return false
}

func (r Run) FinalFixExhausted() bool {
	return r.FinalFixRound == FinalFixLimit || r.FinalFixStopped()
}

func (r Run) CanFixFinalCheck() bool {
	return r.FinalCheckRefused() && r.FinalFixRound < FinalFixLimit && !r.FinalFixStopped()
}
