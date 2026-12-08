package tui

import (
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

// ToolExecutionCard captures real-time tool execution telemetry.
type ToolExecutionCard struct {
	ToolName    string
	Command     string
	Duration    time.Duration
	Status      string // RUNNING, SUCCESS, FAILED
	Summary     string
	Expanded    bool
	OutputLines []string
}

// UIState captures the complete snapshot of canonical runtime state needed for one-screen rendering.
type UIState struct {
	ReadinessBlocker   string
	ProjectID          string
	SessionID          string
	SessionMode        string // "manual" or "auto"
	Goal               model.GoalContract
	UnderstandingState model.UnderstandingState
	TerminationState   model.TerminationState
	Participants       []model.Participant
	ActiveTurn         string
	Claims             []model.Claim
	RecentMessages     []model.AgentMessage
	BudgetConsumed     model.ConsumedBudget
	ActiveQuestion     string
	ActiveBlocker      string
	GitStatus          GitStatusResult
	ActiveToolCard     *ToolExecutionCard
	KnownSecrets       []string
	PendingApprovals   []model.Approval

	// Result of the most recent command. It is carried in state and painted as
	// part of the frame rather than printed directly, so command output cannot
	// scroll the workspace or leave chrome behind in the terminal's scrollback.
	// UpdateAvailable is the tag of a newer published release, when the
	// workspace's own check found one. Empty means nothing was found, which is
	// also what a failed or disabled check leaves behind.
	UpdateAvailable string

	// Marshal is the live snapshot of the active Marshal run; nil when none.
	Marshal *MarshalPanel

	LastCommand       string
	LastOutput        string
	LastOutputIsError bool
}

func countClaims(claims []model.Claim) (verified, contested, supported, stale int) {
	for _, c := range claims {
		switch c.State {
		case model.ClaimStateVerified:
			verified++
		case model.ClaimStateContested:
			contested++
		case model.ClaimStateSupported:
			supported++
		case model.ClaimStateStale:
			stale++
		}
	}
	return
}
