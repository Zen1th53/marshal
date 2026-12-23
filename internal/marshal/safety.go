package marshal

import "strings"

// SafetyPauseReason is the owner-facing sentence for a safety stop.
// The diagnostic stays in Pause.Detail.
func SafetyPauseReason(code string) string {
	switch code {
	case CodeWallTime:
		return "This run was paused by an older version. Active workers can finish and hand in their work."
	case CodeRetriesUsed:
		return "This task reached its automatic fresh-session retry limit."
	case CodeVerificationTimeout:
		return "Repository verification reached its time limit."
	case CodeBudget:
		return "This run was paused by an older version and needs your decision."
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

func (p *Pause) ProviderRetryReason() string {
	return "Automatic retries stopped after a provider failure, retry with /marshal build " + p.TaskID
}

// CutOffStartLimit is how many starts of a task in a row may be cut off by the
// end of Marshal itself before the task waits for the owner.
const CutOffStartLimit = 3

// CutOffStartReason says why Marshal no longer starts the task by itself.
func (p *Pause) CutOffStartReason() string {
	return "Marshal ended unexpectedly three times in a row while it was starting task " + p.TaskID + ", so it no longer starts it by itself."
}

func (p *Pause) DisplayReason() string {
	if p.Code == CodeRetriesUsed && (p.Reason == p.ProviderRetryReason() || p.Reason == p.CutOffStartReason()) {
		return p.Reason
	}
	if p.SafetyDecision() && (p.Code != CodeEscalated || p.Reason == "") {
		return SafetyPauseReason(p.Code)
	}
	reason := p.Reason
	if ManualSafeguardsOptional && p.Code == CodeGovernedRework {
		// Earlier default-edition versions used the execution mode in the label.
		reason = strings.Replace(reason, "governed task ", "task ", 1)
	}
	return PauseRecoveryText(reason)
}
