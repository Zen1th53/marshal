package marshal

// SafetyPauseReason is the owner-facing sentence for a safety stop.
// The diagnostic stays in Pause.Detail.
func SafetyPauseReason(code string) string {
	switch code {
	case CodeWallTime:
		return "This goal reached its wall-time limit. Active workers can finish and hand in their work."
	case CodeRetriesUsed:
		return "This task reached its automatic fresh-session retry limit."
	case CodeVerificationTimeout:
		return "Repository verification reached its time limit."
	case CodeBudget:
		return "The run reached a configured budget boundary."
	case CodeSafetyProviderLimit:
		return "No eligible provider has capacity to continue this task."
	case CodeEscalated:
		return "This task was escalated and needs your decision before it can restart."
	default:
		return ""
	}
}

const (
	SafetyDecisionKind = "safety"
	SafetyStoppedKind  = "safety-stopped"
)

// SafetyDecision distinguishes owner decisions from other resumable pauses.
func (p *Pause) SafetyDecision() bool {
	return p != nil && (p.Kind == SafetyDecisionKind || p.Kind == SafetyStoppedKind)
}

func (p *Pause) DisplayReason() string {
	if p.SafetyDecision() {
		return SafetyPauseReason(p.Code)
	}
	return p.Reason
}
