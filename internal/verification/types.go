// Package verification implements the fail-closed Process 06 decision model.
// Agent statements are inputs; only evidence evaluated here can change a
// verification session or completion attestation.
package verification

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrInvalid         = errors.New("invalid verification record")
	ErrConflict        = errors.New("verification CAS conflict")
	ErrNotFound        = errors.New("verification record not found")
	ErrBindingMismatch = errors.New("verification binding mismatch")
	ErrTampered        = errors.New("verification digest mismatch")
)

type Status string

const (
	StatusPass Status = "PASS"
	// StatusSkipped records a successful exit with skipped or absent tests.
	// StatusNotRun remains the absence of an execution result.
	StatusSkipped Status = "SKIPPED"
	StatusFail    Status = "FAIL"
	StatusBlocked Status = "BLOCKED"
	StatusNotRun  Status = "NOT_RUN"
	StatusUnknown Status = "UNKNOWN"
	// StatusCouldNotRun records that the runtime tried a check and it could
	// not run at all: not found, not started or timed out. It is neither a
	// pass nor a failure.
	StatusCouldNotRun Status = "COULD_NOT_RUN"
)

func (s Status) SuccessfulExit() bool { return s == StatusPass || s == StatusSkipped }

// Holds reports whether a required check with this status holds back
// completion.
func (s Status) Holds() bool {
	return !s.SuccessfulExit() && (s != StatusCouldNotRun || NotRunBlocks)
}

type Decision string

const (
	VerifiedComplete   Decision = "VERIFIED_COMPLETE"
	PartiallySatisfied Decision = "PARTIALLY_SATISFIED"
	VerificationFailed Decision = "VERIFICATION_FAILED"
	Blocked            Decision = "BLOCKED"
	NeedsReexecution   Decision = "NEEDS_REEXECUTION"
	NeedsReplan        Decision = "NEEDS_REPLAN"
	Cancelled          Decision = "CANCELLED"
)

type Binding struct {
	ProjectID, GoalID, PlanID, RunID      string
	GoalRevision, PlanVersion, RunVersion int64
	TreeDigest, EnvironmentDigest         string
}

type Criterion struct {
	ID        string   `json:"id"`
	Mandatory bool     `json:"mandatory"`
	ClaimIDs  []string `json:"claim_ids"`
}

type Claim struct {
	ID            string   `json:"id"`
	CriterionID   string   `json:"criterion_id"`
	Critical      bool     `json:"critical"`
	SemanticScope []string `json:"semantic_scope"`
	EvidenceIDs   []string `json:"evidence_ids"`
}

type Evidence struct {
	ID                                    string `json:"id"`
	ClaimID                               string `json:"claim_id"`
	Kind                                  string `json:"kind"`
	Status                                Status `json:"status"`
	ContentDigest                         string `json:"content_digest"`
	TreeDigest                            string `json:"tree_digest"`
	EnvironmentDigest                     string `json:"environment_digest"`
	Producer, Provider, Oracle, ClusterID string
	Command                               []string `json:"command,omitempty"`
	InputsDigest, OutputDigest            string
	Attempts, Passes                      int
	CreatedAt                             time.Time  `json:"created_at"`
	ExpiresAt                             *time.Time `json:"expires_at,omitempty"`
	// Reason is the producer's own words for its status, kept so a person can
	// read why a criterion was not accepted. It is data for people; the
	// decision reads only Status.
	Reason string `json:"reason,omitempty"`
}

type Contradiction struct {
	ID       string
	ClaimID  string
	Critical bool
	Resolved bool
	Detail   string
}
type Waiver struct {
	ID, CriterionID, Actor, Reason string
	ExpiresAt                      time.Time
	Critical                       bool
}

// RuntimeProof contains bounded observations from the runtime's integrated
// checkout and runtime check runner, not worker claims or model authority.
type RuntimeProof struct {
	ProviderObservations               []RuntimeProviderObservationProof `json:"provider_observations,omitempty"`
	WorkerStartEfforts                 map[string]string                 `json:"worker_start_efforts,omitempty"`
	Head, Base, Tree, Diff, Provenance string
	Checks                             []RuntimeCheckProof
	Honeypot                           []RuntimeHoneypotProof
}

// RuntimeProviderObservationProof binds bounded lifecycle metadata to its exact
// immutable hand-in. Observation is canonical typed JSON, never provider output.
type RuntimeProviderObservationProof struct {
	Task          string `json:"task"`
	HandInAttempt int    `json:"handin_attempt"`
	// ResultCommit is the exact immutable collected hand-in result.
	ResultCommit               string          `json:"result_commit"`
	ProviderResultCommit       string          `json:"provider_result_commit"`
	IntegratedTaskResultCommit string          `json:"integrated_task_result_commit"`
	EvidenceID                 string          `json:"evidence_id"`
	Observation                json.RawMessage `json:"observation"`
}

type RuntimeHoneypotProof struct {
	Task, EventID, ProjectID, SourceTaskID, ScanID, ResultCommit, Outcome, Timestamp string
}

// RuntimeCheckOutput references the complete immutable output, not its preview.
type RuntimeCheckOutput struct {
	ID, Digest, Path string
	Size             int64
}

type RuntimeCheckProof struct {
	OutputArtifact *RuntimeCheckOutput `json:"output_artifact,omitempty"`
	// Isolation is unknown unless observed by the runtime runner.
	Isolation                             string `json:"isolation,omitempty"`
	ID, Task, Head, Tree, Command, Output string
	Criteria                              []string
	ExitCode                              int
}

type Session struct {
	WorkerStartEfforts map[string]string `json:"worker_start_efforts,omitempty"`
	RuntimeProof       *RuntimeProof     `json:"runtime_proof,omitempty"`
	ID                 string            `json:"verification_id"`
	Version            int64             `json:"version"`
	Binding            Binding           `json:"binding"`
	State              Decision          `json:"state"`
	Criteria           []Criterion       `json:"criteria"`
	Claims             []Claim           `json:"claims"`
	Evidence           []Evidence        `json:"evidence"`
	Contradictions     []Contradiction   `json:"contradictions,omitempty"`
	Waivers            []Waiver          `json:"waivers,omitempty"`
	RequiredChecks     map[string]Status `json:"required_checks"`
	// NotRunReasons says, by check ID, why a check could not run.
	NotRunReasons        map[string]string `json:"not_run_reasons,omitempty"`
	KnownBlockers        []string          `json:"known_blockers,omitempty"`
	Limitations          []string          `json:"limitations,omitempty"`
	RiskTier             string            `json:"risk_tier"`
	Cancelled            bool              `json:"cancelled"`
	CreatedAt, UpdatedAt time.Time
}

type CompletionAttestation struct {
	ID                                                 string  `json:"attestation_id"`
	Binding                                            Binding `json:"binding"`
	VerificationID                                     string  `json:"verification_id"`
	VerificationVersion                                int64   `json:"verification_version"`
	CriteriaDigest, ClaimsDigest, EvidenceBundleDigest string
	Decision                                           Decision  `json:"decision"`
	Limitations                                        []string  `json:"limitations,omitempty"`
	WaiverIDs                                          []string  `json:"waiver_ids,omitempty"`
	IssuedAt                                           time.Time `json:"issued_at"`
	Provenance                                         string    `json:"provenance"`
	Digest                                             string    `json:"digest"`
}

// ChecksOnlyPassed is the decision for a run whose owner opted out of the
// final independent model check: every approved check passed on the exact
// integrated head. It is not VerifiedComplete and mints no attestation.
const ChecksOnlyPassed Decision = "CHECKS_ONLY_PASSED"

const ChecksOnlySkipped Decision = "CHECKS_ONLY_SKIPPED"

// DeliveredChecksOnly labels a delivery proven only by approved checks.
const DeliveredChecksOnly = "delivered_checks_only"

// ChecksOnlyObservation is one approved check as the runtime observed it on
// the bound head, in approved order.
type ChecksOnlyObservation struct {
	ID           string `json:"id"`
	Task         string `json:"task"`
	Command      string `json:"command"`
	Status       Status `json:"status"`
	ExitCode     int    `json:"exit_code"`
	OutputDigest string `json:"output_digest,omitempty"`
	// Reason is why the check could not run.
	Reason string `json:"reason,omitempty"`
}

// ChecksOnlyReceipt is the runtime-owned record of an opted-out run's
// approved checks on the head it delivers. Digest covers every
// other field.
type ChecksOnlyReceipt struct {
	ID                   string                  `json:"id"`
	ProjectID            string                  `json:"project_id"`
	RunID                string                  `json:"run_id"`
	GoalID               string                  `json:"goal_id"`
	PlanID               string                  `json:"plan_id"`
	PlanVersion          int64                   `json:"plan_version"`
	ArtifactRevision     int64                   `json:"artifact_revision"`
	PlanDigest           string                  `json:"plan_digest"`
	PolicyDigest         string                  `json:"policy_digest"`
	TargetRef            string                  `json:"target_ref"`
	TargetBefore         string                  `json:"target_before"`
	Head                 string                  `json:"head"`
	Tree                 string                  `json:"tree"`
	ChecksDigest         string                  `json:"checks_digest"`
	Observations         []ChecksOnlyObservation `json:"observations"`
	Actor                string                  `json:"actor,omitempty"`
	Authority            string                  `json:"authority,omitempty"`
	ContextEvidence      []string                `json:"context_evidence,omitempty"`
	ArchitectureEvidence []string                `json:"architecture_evidence,omitempty"`
	OmittedRoles         []string                `json:"omitted_roles"`
	CreatedAt            time.Time               `json:"created_at"`
	Digest               string                  `json:"digest"`
}

// ComputeDigest returns the digest of every field but Digest.
func (r ChecksOnlyReceipt) ComputeDigest() string {
	r.Digest = ""
	data, _ := json.Marshal(r)
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Passed reports whether the receipt is sealed, non-empty and every
// observation passed.
func (r ChecksOnlyReceipt) Passed() bool {
	return r.DeliveryEligible() && !r.HasSkippedChecks()
}

// HasSkippedChecks reports a check that did not run in full or at all.
func (r ChecksOnlyReceipt) HasSkippedChecks() bool {
	for _, o := range r.Observations {
		if o.Status == StatusSkipped || o.Status == StatusCouldNotRun {
			return true
		}
	}
	return false
}

// HasSkippedChecks reports a check that did not run in full or at all.
func (s Session) HasSkippedChecks() bool {
	for _, status := range s.RequiredChecks {
		if status == StatusSkipped || status == StatusCouldNotRun {
			return true
		}
	}
	return false
}

// DeliveryEligible requires sealed zero-exit evidence, including reported skips.
// A check that could not run holds it back only where NotRunBlocks.
func (r ChecksOnlyReceipt) DeliveryEligible() bool {
	if r.ID == "" || r.Head == "" || r.Tree == "" || len(r.Observations) == 0 || r.Digest == "" || r.Digest != r.ComputeDigest() {
		return false
	}
	for _, o := range r.Observations {
		if o.Status.Holds() || o.Status.SuccessfulExit() != (o.ExitCode == 0) {
			return false
		}
	}
	return true
}
