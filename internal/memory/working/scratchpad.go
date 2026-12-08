package working

import (
	"errors"
	"time"
)

var (
	ErrCASConflict  = errors.New("working memory CAS revision conflict")
	ErrSlotNotFound = errors.New("working memory slot not found")
)

type SlotType string

const (
	SlotHypothesis            SlotType = "hypothesis"
	SlotPlanState             SlotType = "plan_state"
	SlotActiveSymbols         SlotType = "active_symbols"
	SlotBlockers              SlotType = "blockers"
	SlotTemporaryObservations SlotType = "temporary_observations"
	SlotToolResults           SlotType = "tool_results"
	SlotFinding               SlotType = "finding"
	SlotDecision              SlotType = "decision"
	SlotConstraint            SlotType = "constraint"
	SlotFailedApproach        SlotType = "failed_approach"
	SlotArtifactReference     SlotType = "artifact_reference"
	SlotOpenQuestion          SlotType = "open_question"
	SlotHandoffNote           SlotType = "handoff_note"
)

type WorkingSlot struct {
	Type        SlotType  `json:"type"`
	Value       string    `json:"value"`
	Revision    int       `json:"revision"`
	Pinned      bool      `json:"pinned"`
	LastAgentID string    `json:"last_agent_id"`
	Provider    string    `json:"provider,omitempty"`
	SessionID   string    `json:"session_id,omitempty"`
	RunID       string    `json:"run_id,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}
