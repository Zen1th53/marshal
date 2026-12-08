package model

import (
	"time"
)

// Interpretation represents an agent's independent, unanchored reading of intent.
type Interpretation struct {
	ID               string           `json:"id"`
	GoalID           string           `json:"goal_id"`
	GoalRevision     int64            `json:"goal_revision"`
	SessionID        string           `json:"session_id"`
	Author           AuthorProvenance `json:"author"`
	DesiredOutcome   string           `json:"desired_outcome"`
	ExpectedArtifact string           `json:"expected_artifact"`
	Scope            []string         `json:"scope"`
	IdentifiedRisks  []string         `json:"identified_risks"`
	Constraints      []Constraint     `json:"constraints"`
	Assumptions      []Assumption     `json:"assumptions"`
	SuccessCriteria  []string         `json:"success_criteria"`
	IsDestructive    bool             `json:"is_destructive"`
	Ambiguities      []string         `json:"ambiguities"`
	SubmittedAt      time.Time        `json:"submitted_at"`
}

// InterpretationRequirement specifies the diversity & count constraints for blind interpretation.
type InterpretationRequirement struct {
	MinInterpreters             int    `json:"min_interpreters"`
	RequireHeterogeneousHarness bool   `json:"require_heterogeneous_harness"`
	RequireDifferentModels      bool   `json:"require_different_models"`
	Reason                      string `json:"reason"`
}

type DivergenceKind string

const (
	DivergenceScope       DivergenceKind = "SCOPE_MISMATCH"
	DivergenceOutcome     DivergenceKind = "OUTCOME_MISMATCH"
	DivergenceConstraint  DivergenceKind = "CONSTRAINT_CONFLICT"
	DivergenceDestructive DivergenceKind = "DESTRUCTIVE_ACTION_DISAGREEMENT"
	DivergenceAssumptions DivergenceKind = "CONTRADICTORY_ASSUMPTIONS"
)

// Divergence details a material contradiction or ambiguity between independent interpretations.
type Divergence struct {
	Kind        DivergenceKind `json:"kind"`
	Field       string         `json:"field"`
	Description string         `json:"description"`
	Question    string         `json:"question"`
	Impact      string         `json:"impact"`
	Options     []string       `json:"options"`
}

// InterpretationResolution records the outcome of comparing blind interpretations.
// UX rule: No artificial percentages. State is strictly READY or NEEDS_INPUT.
type InterpretationResolution struct {
	ID                 string               `json:"id"`
	SessionID          string               `json:"session_id"`
	GoalID             string               `json:"goal_id"`
	GoalRevision       int64                `json:"goal_revision"`
	State              UnderstandingState   `json:"state"` // READY or NEEDS_INPUT
	RequiredCount      int                  `json:"required_count"`
	CollectedCount     int                  `json:"collected_count"`
	Divergences        []Divergence         `json:"divergences,omitempty"`
	ConcreteQuestions  []UnresolvedDecision `json:"concrete_questions,omitempty"`
	ConsensusConfirmed bool                 `json:"consensus_confirmed"`
	Message            string               `json:"message"`
	ResolvedAt         time.Time            `json:"resolved_at"`
}
