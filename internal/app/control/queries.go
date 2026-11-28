package control

import (
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

type MemoryOverview struct {
	ProjectID string
	Limits    viewdata.MemoryOverviewLimits
}

func (MemoryOverview) query() {}

type MemoryRecord struct{ ProjectID, ID string }

func (MemoryRecord) query() {}

type ProviderOverview struct {
	ProjectID string
	At        time.Time
}

func (ProviderOverview) query() {}

type PlanOverview struct{ RunID string }

func (PlanOverview) query() {}

type VerifyOverview struct{ RunID string }

func (VerifyOverview) query() {}

type SecurityOverview struct{ ProjectID, RunID string }

func (SecurityOverview) query() {}

type ActiveGoal struct{ SessionID string }

func (ActiveGoal) query() {}

type GoalRevision struct {
	ID       string
	Revision int64
}

func (GoalRevision) query() {}

type Budget struct {
	SessionID, GoalID string
	Revision          int64
}

func (Budget) query() {}

type GoalTermination struct {
	SessionID, GoalID string
	Revision          int64
}

func (GoalTermination) query() {}

type ActiveLease struct{ TaskID string }

func (ActiveLease) query() {}

type Grant struct{ ID string }

func (Grant) query() {}

type SchemaVersion struct{}

func (SchemaVersion) query() {}

type ObjectCount struct{ Table string }

func (ObjectCount) query() {}

type Settings struct{ ProjectID, Root string }

func (Settings) query() {}

type ExecutionPlan struct{ ProjectID projectid.ID }

func (ExecutionPlan) query() {}

type Tasks struct{}

func (Tasks) query() {}

type Agents struct{}

func (Agents) query() {}

type Artifacts struct{}

func (Artifacts) query() {}

type Events struct{}

func (Events) query() {}

type ExecutionRuns struct{}

func (ExecutionRuns) query() {}

type CodexModelPreference struct{}

func (CodexModelPreference) query() {}

type ClaudeModelPreference struct{}

func (ClaudeModelPreference) query() {}

type ProviderModels struct{ Name string }

func (ProviderModels) query() {}

type Integrity struct{}

func (Integrity) query() {}

type QuickCheck struct{}

func (QuickCheck) query() {}

type LatestMarshalRun struct{ ProjectID string }

func (LatestMarshalRun) query() {}

type MarshalDecisions struct{ RunID string }

func (MarshalDecisions) query() {}

type NativeProviderModels struct{ Name, Binary string }

func (NativeProviderModels) query() {}

type LocalCodexSkills struct{}

func (LocalCodexSkills) query() {}

type PreviewCodexSkill struct{ Name string }

func (PreviewCodexSkill) query() {}

type CodexPlugins struct{}

func (CodexPlugins) query() {}

// ErrNoRuntime is shared with local presentation error classification.
var ErrNoRuntime = errors.New("no runtime is attached to this workspace")

type CodexBoundary struct{}

func (CodexBoundary) query() {}
