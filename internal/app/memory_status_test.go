package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func TestMemoryStatusReportCountsHonestly(t *testing.T) {
	r, _ := memoryOperatorRuntime(t)
	empty, err := r.MemoryStatusReport(t.Context(), "")
	if err != nil || !empty.Healthy || empty.SchemaVersion == 0 || empty.Version != "2.0.0" || empty.Mandatory.RecordCap != projectcontext.MaximumRequiredMemoryRefs || empty.Mandatory.ByteCap != projectcontext.MaximumPacketBytes {
		t.Fatalf("empty report %+v %v", empty, err)
	}
	base := empty.Total
	ownerTestMemory(t, r, "MEM-status-agent", nil)
	ownerTestMemory(t, r, "MEM-status-candidate", func(m *model.MemoryRecordV2) { m.Lifecycle = model.MemoryCandidate })
	ownerTestMemory(t, r, "MEM-status-session", func(m *model.MemoryRecordV2) { m.Scope, m.ScopeID = "session", "SESSION-1" })
	confirmed := ownerTestMemory(t, r, "MEM-status-confirmed", func(m *model.MemoryRecordV2) {
		m.Authority = model.AuthorityOperator
		m.ExtMeta = map[string]any{"category": "preference"}
	})
	report, err := r.MemoryStatusReport(t.Context(), r.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != base+4 || report.Candidates != 1 || report.AwaitingConfirmation != 1 || report.Confirmed != 1 || report.SessionHistory != 1 || report.ByCategory["preference"] != 1 || report.ByAuthority["operator"] != 1 || report.ByLifecycle["candidate"] != 1 {
		t.Fatalf("report %+v", report)
	}
	if report.Mandatory.Records != 1 || report.Mandatory.Bytes != len(confirmed.Title)+len(confirmed.Body) || !report.Healthy || len(report.Warnings) != 0 {
		t.Fatalf("mandatory %+v", report)
	}
	if line := report.MemoryStatusLine(); !strings.HasPrefix(line, "status=healthy records=") || !strings.Contains(line, "awaiting=1 confirmed=1 mandatory_estimate=0%") || !strings.Contains(line, "saved_candidates=") {
		t.Fatalf("status line %q", line)
	}
	// At 80% of what one plan carries the report warns; at 100% it is unhealthy.
	big := strings.Repeat("w", 16000)
	for i := 0; i < 6; i++ {
		ownerTestMemory(t, r, "MEM-status-big-"+string(rune('a'+i)), func(m *model.MemoryRecordV2) { m.Authority = model.AuthorityOperator; m.Body = big })
	}
	warned, err := r.MemoryStatusReport(t.Context(), "")
	if err != nil || !warned.Healthy || len(warned.Warnings) != 1 || warned.Mandatory.Percent < projectcontext.MandatoryWarnPercent || !strings.Contains(warned.Warnings[0], "tombstone or merge old entries") {
		t.Fatalf("warning report %+v %v", warned, err)
	}
	for i := 0; i < 2; i++ {
		ownerTestMemory(t, r, "MEM-status-full-"+string(rune('a'+i)), func(m *model.MemoryRecordV2) { m.Authority = model.AuthorityOperator; m.Body = big })
	}
	full, err := r.MemoryStatusReport(t.Context(), "")
	if err != nil || full.Healthy || len(full.Problems) != 1 || full.Mandatory.Percent < 100 {
		t.Fatalf("full report %+v %v", full, err)
	}
}
