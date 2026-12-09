// Package viewdata defines persistence-neutral secondary view projections.
package viewdata

import (
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

type MemoryOverviewLimits struct {
	Queue   int
	Recalls int
}

type MemoryOverview struct {
	Counts      MemoryOverviewCounts
	ReviewQueue []MemoryReviewQueueItem
	// ConfirmQueue lists durable/verified agent-authority records that are not
	// session history, newest updated first, at most Limits.Queue.
	ConfirmQueue []MemoryReviewQueueItem
	// AwaitingConfirmation is the total of the ConfirmQueue set.
	AwaitingConfirmation int
	// Confirmed lists owner-confirmed (durable/verified operator or policy
	// authority) records, newest updated first, at most Limits.Queue;
	// ConfirmedCount is their total, as memory status counts them.
	Confirmed      []MemoryReviewQueueItem
	ConfirmedCount int
	RecentRecalls  MemoryRecentRecalls
	MCPTools       MemoryMCPTools
	Snapshots      MemorySnapshots
}

type MemoryOverviewCounts struct {
	Total      int
	ByKindLife map[string]map[string]int
	// ImportedSessions are earlier provider sessions Marshal imported and
	// set aside by itself (rejected session history): not a decision of
	// the owner, so not counted as rejected.
	ImportedSessions int
}

type MemoryReviewQueueItem struct {
	ID         string
	Kind       model.MemoryKind
	Title      string
	Confidence model.MemoryConfidence
	Authority  model.MemoryAuthority
	CreatedAt  *time.Time

	Lifecycle     model.MemoryLifecycle
	Revision      int64
	ContentDigest string
	Category      model.MemoryCategory
	// Corrects names the confirmed record this one replaces once the owner
	// confirms it: a correction waiting for the owner.
	Corrects string
}

type MemoryRecentRecalls struct {
	TotalReceipts int
	Recent        []MemoryReceiptSummary
}

type MemoryReceiptSummary struct {
	ReceiptID     string
	CallerID      string
	QueryDigest   string
	TaskID        string
	RunID         string
	Provider      string
	DeniedCount   int
	OutcomeStatus string
	CreatedAt     time.Time
}

type MemoryMCPTools struct {
	CandidatesCount int
	ProposalsCount  int
}

type MemorySnapshots struct {
	TotalSnapshots int
	NewestSnapshot *time.Time
}

type ProviderStatus struct {
	Provider        string
	Model           string
	VerifiedAt      time.Time
	ExpiresAt       time.Time
	Expired         bool
	LastLimitAt     time.Time
	LastLimitReason string
	// LimitUntil is when the newest cooldown says the provider takes work
	// again; zero when the newest limit did not say.
	LimitUntil  time.Time
	ActiveLanes int
	// CheckUnusable is why the newest final check or review could not use
	// this provider ("its headless mode refuses ... (permission denied)");
	// empty when no check failed on it.
	CheckUnusable string
}

type PlanOverview struct {
	RunID       string
	PlanID      string
	PlanVersion int64
	RunState    marshal.RunState
	// Tasks are the run's tasks in plan order, each with the tasks it
	// needs as the approved plan names them.
	Tasks []PlanTask
	// Versions are the plan's stored versions, newest first; empty for a
	// run whose plan has no stored versions, such as a headless draft.
	Versions []PlanVersion
}

type PlanTask struct {
	ID, Title, Worker, ParentID string
	State                       marshal.TaskState
	// DependsOn is the tasks this one needs, as the approved plan names
	// them.
	DependsOn []string
	// Scope is the files the task may change.
	Scope []string
}

type PlanVersion struct {
	Version int64
	// State is the plan's state at that version: APPROVED, STALE, ….
	State string
	// Supersedes is the version this one replaced; 0 for the first.
	Supersedes int64
	// Reason is why the version exists, as recorded with it.
	Reason string
	At     time.Time
	// Current is set on the version the run runs.
	Current bool
}

type VerifyOverview struct {
	RunID string
	Tasks []VerifyTask
	// Verifier is the newest independent verifier record; nil before one.
	Verifier *VerifyVerifier
	// Session is the run's newest verification session; nil before one.
	Session *VerifySession
	// Architecture is the newest architecture compatibility review bound
	// to this run; nil before one, and always nil in the default edition.
	Architecture *VerifyArchitecture
}

type VerifyTask struct {
	ID, Title string
	State     marshal.TaskState
	// Worker is the task's worker; WorkerProvider is the provider its
	// newest hand-in names, or the worker when it names none.
	Worker, WorkerProvider string
	// Attempt is the newest hand-in attempt; 0 before the first hand-in,
	// and then Claims is empty.
	Attempt int
	// Reviewer is who checked the hand-in: the cross-reviewer when there is
	// one, else the Marshal's reviewer. ReviewerProvider is the
	// cross-reviewer's provider, empty without a cross-review.
	Reviewer, ReviewerProvider string
	// OtherProvider is set when a cross-reviewer from a provider other
	// than the worker's checked the hand-in.
	OtherProvider bool
	// Verdict is the review's verdict; empty before a review.
	Verdict marshal.Verdict
	Claims  []VerifyClaim
}

func (t VerifyTask) Supported() int {
	n := 0
	for _, c := range t.Claims {
		if c.Status == ClaimSupported {
			n++
		}
	}
	return n
}

type VerifyClaim struct {
	// Status is ClaimSupported, ClaimUnsupported or ClaimUnknown.
	Status string
	Text   string
	// Evidence is the evidence reference: a check id, a file or the
	// review's reason.
	Evidence string
	// CheckedBy is who checked the claim: "runtime" for re-run checks, else
	// the reviewer.
	CheckedBy string
	// Criterion marks an approved acceptance criterion, as against a claim
	// the worker reported.
	Criterion bool
}

type VerifyVerifier struct {
	Reviewer, Provider, Verdict, Commit string
	Findings                            []string
	// Error is why the record was refused, if it was.
	Error string
	// SameProvider is set when no provider other than a worker's was free.
	SameProvider bool
	At           time.Time
}

type VerifySession struct {
	ID    string
	State string
	At    time.Time
}

type VerifyArchitecture struct {
	ReceiptID, Outcome, ReasonCode, Provider string
	// Pass, Fail and Unknown count the review's obligation assessments.
	Pass, Fail, Unknown int
	At                  time.Time
}

type SecurityOverview struct {
	RunID string
	// Egress is the run's newest egress decisions, newest first.
	Egress []SecurityEgress
	// Leases is the active bounded credential leases, soonest to end first.
	Leases []SecurityLease
	// Audit is the newest audit records, newest first.
	Audit []SecurityAudit
	// HoneypotTrips counts HONEYPOT_HIT records among the newest audit
	// records; HoneypotPartial is set when there are more records than
	// were read, so older trips may not be counted.
	HoneypotTrips   int
	HoneypotPartial bool
	// Unconfined is the newest lane that ran unconfined on the host; nil
	// before one, and always nil in the default edition, which refuses to.
	Unconfined *SecurityUnconfined
}

type SecurityEgress struct {
	Sequence int64
	// Decision is EgressAllowed, EgressWaiting or EgressDenied.
	Decision string
	// Worker is the worker or agent; Task its store task; RunID the worker
	// run whose broker decided, which a pending inbox request names.
	Worker, Task, RunID string
	// Endpoint is host:port.
	Endpoint string
	Reason   string
	At       time.Time
}

type SecurityLease struct {
	ID, Worker, Task, Purpose string
	// Secret is provider/name of the leased secret.
	Secret  string
	State   string
	Expires time.Time
}

type SecurityAudit struct {
	At            time.Time
	Type, Subject string
}

type SecurityUnconfined struct {
	Worker, Task, Cause string
	At                  time.Time
}

const (
	ClaimSupported   = "SUPPORTED"
	ClaimUnsupported = "UNSUPPORTED"
	ClaimUnknown     = "UNKNOWN"
	EgressAllowed    = "allowed"
	EgressWaiting    = "waiting"
	EgressDenied     = "denied"
)

type MarshalRecord[T any] struct {
	Value    T
	Revision int64
}
