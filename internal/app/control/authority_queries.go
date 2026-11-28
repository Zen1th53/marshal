package control

import (
	"github.com/Zen1th53/marshal/internal/projectid"
)

type AuthorityScope struct {
	SessionID, CurrentRun string
	ProjectID             projectid.ID
}
type AuthorityGetRun struct {
	Scope AuthorityScope
	RunID string
}

func (AuthorityGetRun) query() {}

type AuthorityCurrentRunID struct{ Scope AuthorityScope }

func (AuthorityCurrentRunID) query() {}

type AuthorityTask struct {
	Scope  AuthorityScope
	TaskID string
}

func (AuthorityTask) query() {}

type AuthorityPendingApprovals struct{ Scope AuthorityScope }

func (AuthorityPendingApprovals) query() {}

type AuthorityResolvedApprovals struct{ Scope AuthorityScope }

func (AuthorityResolvedApprovals) query() {}

type AuthorityApproval struct {
	Scope      AuthorityScope
	ApprovalID string
}

func (AuthorityApproval) query() {}

type AuthorityCurrentPlan struct{ Scope AuthorityScope }

func (AuthorityCurrentPlan) query() {}

type AuthorityCheckpoint struct {
	Scope        AuthorityScope
	CheckpointID string
}

func (AuthorityCheckpoint) query() {}

type AuthorityCheckpoints struct{ Scope AuthorityScope }

func (AuthorityCheckpoints) query() {}

type AuthorityActiveCanaries struct{ Scope AuthorityScope }

func (AuthorityActiveCanaries) query() {}

type AuthorityCanary struct {
	Scope    AuthorityScope
	CanaryID string
}

func (AuthorityCanary) query() {}

type AuthorityExecutionPlan struct{ Scope AuthorityScope }

func (AuthorityExecutionPlan) query() {}

type AuthorityVerification struct {
	Scope     AuthorityScope
	SessionID string
}

func (AuthorityVerification) query() {}

type AuthorityCurrentVerification struct{ Scope AuthorityScope }

func (AuthorityCurrentVerification) query() {}

type AuthorityAttestation struct {
	Scope     AuthorityScope
	SessionID string
}

func (AuthorityAttestation) query() {}

type AuthorityPlanTasks struct{ Scope AuthorityScope }

func (AuthorityPlanTasks) query() {}

type AuthorityMemoryRecord struct {
	Scope    AuthorityScope
	MemoryID string
}

func (AuthorityMemoryRecord) query() {}

type AuthorityRecallRecent struct {
	Scope AuthorityScope
	Limit int
}

func (AuthorityRecallRecent) query() {}

type AuthorityRuntimeStatus struct{ Scope AuthorityScope }

func (AuthorityRuntimeStatus) query() {}

type AuthorityCollectResources struct{ Scope AuthorityScope }

func (AuthorityCollectResources) query() {}

type AuthorityTokenMetadata struct{ Scope AuthorityScope }

func (AuthorityTokenMetadata) query() {}

type AuthorityCodexHealth struct{ Scope AuthorityScope }

func (AuthorityCodexHealth) query() {}

type AuthorityCodexDoctor struct{ Scope AuthorityScope }

func (AuthorityCodexDoctor) query() {}

type AuthorityClaudeHealth struct{ Scope AuthorityScope }

func (AuthorityClaudeHealth) query() {}

type AuthorityClaudeDoctor struct{ Scope AuthorityScope }

func (AuthorityClaudeDoctor) query() {}

type AuthorityCodexSessions struct{ Scope AuthorityScope }

func (AuthorityCodexSessions) query() {}

type AuthorityClaudeSessions struct{ Scope AuthorityScope }

func (AuthorityClaudeSessions) query() {}

type AuthorityGoalProgress struct{ Scope AuthorityScope }

func (AuthorityGoalProgress) query() {}

type AuthorityDefaultCodexDispatchAgent struct{ Scope AuthorityScope }

func (AuthorityDefaultCodexDispatchAgent) query() {}

type AuthorityDefaultClaudeDispatchAgent struct{ Scope AuthorityScope }

func (AuthorityDefaultClaudeDispatchAgent) query() {}

type AuthoritySelectedCodexModel struct{ Scope AuthorityScope }

func (AuthoritySelectedCodexModel) query() {}

type AuthoritySelectedClaudeModel struct{ Scope AuthorityScope }

func (AuthoritySelectedClaudeModel) query() {}

type AuthorityVerifyStateBackup struct {
	Scope      AuthorityScope
	BackupPath string
}

func (AuthorityVerifyStateBackup) query() {}
