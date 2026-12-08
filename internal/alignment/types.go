package alignment

import (
	"time"
)

type CheckType string

const (
	CheckScopeLock              CheckType = "SCOPE_LOCK"
	CheckBlastRadius            CheckType = "BLAST_RADIUS"
	CheckForbiddenOps           CheckType = "FORBIDDEN_OPERATIONS"
	CheckDeletionAsSatisfaction CheckType = "DELETION_AS_SATISFACTION"
	CheckValidationRemoval      CheckType = "VALIDATION_REMOVAL"
	CheckOutcomeMismatch        CheckType = "OUTCOME_MISMATCH"
	CheckGoalDrift              CheckType = "GOAL_DRIFT"
)

type Violation struct {
	Type             CheckType `json:"type"`
	Severity         string    `json:"severity"` // "BLOCKING", "WARNING"
	Path             string    `json:"path,omitempty"`
	Message          string    `json:"message"`
	RequiresApproval bool      `json:"requires_approval"`
}

type Result struct {
	Passed          bool        `json:"passed"`
	Violations      []Violation `json:"violations,omitempty"`
	PredictedFiles  []string    `json:"predicted_files,omitempty"`
	ObservedFiles   []string    `json:"observed_files,omitempty"`
	PredictedRadius int         `json:"predicted_radius"`
	ObservedRadius  int         `json:"observed_radius"`
	EvaluatedAt     time.Time   `json:"evaluated_at"`
}
