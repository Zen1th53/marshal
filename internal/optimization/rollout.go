package optimization

import (
	"fmt"
	"strings"
	"time"
)

// CanaryState is where a bounded rollout currently stands.
type CanaryState string

const (
	CanaryPending CanaryState = "PENDING"
	CanaryRunning CanaryState = "RUNNING"
)

// Canary is a bounded rollout of one promoted candidate.
type Canary struct {
	ID          string `json:"canary_id"`
	CandidateID string `json:"candidate_id"`
	BaselineID  string `json:"baseline_id"`
	// Exposure is the fraction of eligible traffic the candidate controls.
	Exposure float64 `json:"exposure"`
	// EligibleTaskClasses bounds which work the canary may touch at all.
	EligibleTaskClasses []string `json:"eligible_task_classes"`
	// MaxTasks and Deadline bound the canary in both work and time, so a
	// forgotten canary expires rather than becoming a silent global rollout.
	MaxTasks int       `json:"max_tasks"`
	Deadline time.Time `json:"deadline"`
	// RollbackTriggers are the conditions that end the canary automatically.
	RollbackTriggers []Trigger `json:"rollback_triggers"`
	// RequiresFullReview marks a security-sensitive or critical change, which
	// cannot ride a canary into production on evidence alone.
	RequiresFullReview bool        `json:"requires_full_review"`
	State              CanaryState `json:"state"`
	StartedAt          time.Time
	// Results accumulate as the canary runs. Every attempt is kept.
	Results []ExperimentResult `json:"results,omitempty"`
	// RollbackReason records why a canary was taken back.
	RollbackReason string `json:"rollback_reason,omitempty"`
}

// Trigger is a condition that ends a canary and restores the baseline.
type Trigger struct {
	Metric string `json:"metric"`
	// Threshold is the value at which the trigger fires.
	Threshold float64 `json:"threshold"`
	// HigherIsWorse orients the comparison for this metric.
	HigherIsWorse bool   `json:"higher_is_worse"`
	Reason        string `json:"reason"`
}

// ValidateCanary refuses a rollout that is not actually bounded.
//
// Each requirement here exists because its absence turns a canary into an
// unmonitored global change: no scope means everything, no cap means forever,
// no trigger means nothing stops it.
func ValidateCanary(c Canary, g Governance) error {
	if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.CandidateID) == "" {
		return fmt.Errorf("%w: canary identity", ErrInvalid)
	}
	if strings.TrimSpace(c.BaselineID) == "" {
		return fmt.Errorf("%w: canary needs a baseline to compare against", ErrInvalid)
	}
	if c.Exposure <= 0 {
		return fmt.Errorf("%w: canary needs a positive exposure", ErrInvalid)
	}
	if g.MaxCanaryExposure > 0 && c.Exposure > g.MaxCanaryExposure {
		return fmt.Errorf("%w: exposure %.2f exceeds the governed maximum %.2f",
			ErrVeto, c.Exposure, g.MaxCanaryExposure)
	}
	if c.Exposure >= 1.0 {
		return fmt.Errorf("%w: a canary controlling all traffic is a global rollout", ErrVeto)
	}
	if len(c.EligibleTaskClasses) == 0 {
		return fmt.Errorf("%w: canary needs an eligible task scope", ErrInvalid)
	}
	if c.MaxTasks <= 0 {
		return fmt.Errorf("%w: canary needs a task bound", ErrInvalid)
	}
	if c.Deadline.IsZero() {
		return fmt.Errorf("%w: canary needs a deadline", ErrInvalid)
	}
	if len(c.RollbackTriggers) == 0 {
		return fmt.Errorf("%w: canary needs at least one rollback trigger", ErrInvalid)
	}
	if c.RequiresFullReview {
		// A security-sensitive change does not get to prove itself in
		// production. It goes back through the lifecycle.
		return fmt.Errorf("%w: security-sensitive change requires the full Process 03 to 06 flow, not a canary", ErrVeto)
	}
	return nil
}
