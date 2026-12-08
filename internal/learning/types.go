// Package learning defines Process 07 values embedded in stored optimization evidence.
package learning

import "time"

// Outcome is the Process 06 completion state recorded in optimization evidence.
type Outcome string

const (
	OutcomeVerifiedComplete Outcome = "VERIFIED_COMPLETE"
	OutcomePartial          Outcome = "PARTIAL"
	OutcomeFailed           Outcome = "FAILED"
	OutcomeBlocked          Outcome = "BLOCKED"
)

// EvidenceRef points at the evidence that supports a claim, and records the
// cluster it came from so repetitions of one source cannot look independent.
type EvidenceRef struct {
	ID        string `json:"evidence_id"`
	ClusterID string `json:"cluster_id"`
	Digest    string `json:"digest"`
	Kind      string `json:"kind"`
	Observed  time.Time
}

// ReplayClass describes how faithfully a recorded run can be reproduced.
// A run is not replayable just because its inputs were recorded; external
// dependencies and unrecorded environment make the weaker classes honest.
type ReplayClass string

const ReplayExact ReplayClass = "EXACT"
