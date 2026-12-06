package app

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// MemoryMandatoryBudget is how much of one plan's required memory budget the
// owner-confirmed (contract-eligible) records use.
type MemoryMandatoryBudget struct {
	Records   int `json:"records"`   // eligible (owner-confirmed) records
	RecordCap int `json:"recordCap"` // projectcontext.MaximumRequiredMemoryRefs
	Bytes     int `json:"bytes"`     // sum len(title)+len(body) of eligible records
	ByteCap   int `json:"byteCap"`   // projectcontext.MaximumPacketBytes
	Percent   int `json:"percent"`   // max of the two ratios, 0..100+; an estimate: dispatch measures the encoded contract
}

// MemoryStatusReport is the honest memory status: counts read from the
// store, never a hard-coded health claim.
type MemoryStatusReport struct {
	ProjectID            string                `json:"project_id"`
	Version              string                `json:"version"` // "2.0.0"
	SchemaVersion        int                   `json:"schema_version"`
	Healthy              bool                  `json:"healthy"` // false when a read failed or Percent >= 100
	Problems             []string              `json:"problems,omitempty"`
	Warnings             []string              `json:"warnings,omitempty"` // Percent >= MandatoryWarnPercent
	Total                int                   `json:"total"`
	ByLifecycle          map[string]int        `json:"by_lifecycle"`
	ByAuthority          map[string]int        `json:"by_authority"` // durable/verified only
	ByCategory           map[string]int        `json:"by_category"`  // durable/verified, non-session
	SessionHistory       int                   `json:"session_history"`
	Candidates           int                   `json:"candidates"`
	AwaitingConfirmation int                   `json:"awaiting_confirmation"`
	Confirmed            int                   `json:"confirmed"`
	Mandatory            MemoryMandatoryBudget `json:"mandatory"`
}

// MemoryStatusReport reads the project's memory counts. It needs no owner
// context: it discloses counts only. projectID "" means this project. The
// error is returned only when the store cannot be reached; a failed read
// otherwise yields Healthy=false with the problem named.
func (r *Runtime) MemoryStatusReport(ctx context.Context, projectID string) (MemoryStatusReport, error) {
	if r == nil || r.store == nil {
		return MemoryStatusReport{}, fmt.Errorf("%w: memory store is unavailable", model.ErrUnavailable)
	}
	if projectID == "" {
		projectID = r.ProjectID()
	}
	report := MemoryStatusReport{ProjectID: projectID, Version: "2.0.0", Healthy: true, ByLifecycle: map[string]int{}, ByAuthority: map[string]int{}, ByCategory: map[string]int{}}
	report.Mandatory.RecordCap = projectcontext.MaximumRequiredMemoryRefs
	report.Mandatory.ByteCap = projectcontext.MaximumPacketBytes
	version, err := r.store.SchemaVersion(ctx)
	if err != nil {
		return report, err
	}
	report.SchemaVersion = version
	counts, err := r.store.MemoryStatusCounts(ctx, projectID)
	if err != nil {
		report.Healthy = false
		report.Problems = append(report.Problems, "memory counts could not be read: "+err.Error())
		return report, nil
	}
	report.Total = counts.Total
	report.ByLifecycle, report.ByAuthority, report.ByCategory = counts.ByLifecycle, counts.ByAuthority, counts.ByCategory
	report.SessionHistory, report.Candidates = counts.SessionHistory, counts.Candidates
	report.AwaitingConfirmation, report.Confirmed = counts.Awaiting, counts.Confirmed
	report.Mandatory.Records, report.Mandatory.Bytes = counts.Confirmed, counts.ConfirmedBytes
	report.Mandatory.Percent = max(counts.Confirmed*100/projectcontext.MaximumRequiredMemoryRefs, counts.ConfirmedBytes*100/projectcontext.MaximumPacketBytes)
	switch {
	case report.Mandatory.Percent >= 100:
		report.Healthy = false
		report.Problems = append(report.Problems, fmt.Sprintf("Owner-confirmed memory uses about %d%% of what one plan can carry; a contract naming all of it cannot be accepted. Tombstone or merge old entries", report.Mandatory.Percent))
	case report.Mandatory.Percent >= projectcontext.MandatoryWarnPercent:
		report.Warnings = append(report.Warnings, fmt.Sprintf("Owner-confirmed memory uses about %d%% of what one plan can carry; tombstone or merge old entries", report.Mandatory.Percent))
	}
	return report, nil
}

// MemoryStatusLine is the one-line human form used by the CLI.
func (s MemoryStatusReport) MemoryStatusLine() string {
	state := "healthy"
	if !s.Healthy {
		state = "unhealthy"
	}
	// saved_candidates counts candidate rows in the store; a live MCP
	// submission still waiting for its decision card on the Board is not one
	// yet. mandatory_estimate measures raw title and body bytes, while
	// dispatch measures the encoded contract, which is larger.
	return fmt.Sprintf("status=%s records=%d saved_candidates=%d awaiting=%d confirmed=%d mandatory_estimate=%d%% schema=v%d", state, s.Total, s.Candidates, s.AwaitingConfirmation, s.Confirmed, s.Mandatory.Percent, s.SchemaVersion)
}
