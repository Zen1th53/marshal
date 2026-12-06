package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

// writeOldConfirmedUnderNewerRows writes one owner-confirmed decision, then
// more newer project rows than any created_at scan reads. Confirming keeps
// created_at, so only a read of the confirmed set itself still finds it.
func writeOldConfirmedUnderNewerRows(t *testing.T, st *store.Store, project string) model.MemoryRecordV2 {
	t.Helper()
	base := time.Now().UTC().Add(-30 * 24 * time.Hour)
	old := model.MemoryRecordV2{ID: "MEM-old-confirmed", ProjectID: project, Kind: model.MemoryKindDecision, Lifecycle: model.MemoryDurable, Confidence: model.ConfidenceInferred,
		Authority: model.AuthorityOperator, Title: "OLD-CONFIRMED-DECISION", Body: "Keep the report format stable.", Scope: "project", ScopeID: project,
		Source: model.MemorySource{Kind: "live_mcp", Reference: "marshal"}, ExtMeta: map[string]any{model.MemoryExtMetaCategory: string(model.MemoryCategoryDecision)},
		ObservedAt: base, ValidFrom: base, CreatedAt: base, UpdatedAt: base}
	if err := st.WriteMemoryV2(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 401; i++ {
		at := base.Add(time.Duration(i+1) * time.Minute)
		rec := model.MemoryRecordV2{ID: fmt.Sprintf("MEM-newer-%03d", i), ProjectID: project, Kind: model.MemoryKindSemantic, Lifecycle: model.MemoryCandidate, Confidence: model.ConfidenceInferred,
			Authority: model.AuthorityAgent, Title: fmt.Sprintf("newer note %d", i), Body: "an unreviewed note", Scope: "project", ScopeID: project,
			Source: model.MemorySource{Kind: "live_mcp", Reference: "marshal"}, ObservedAt: at, ValidFrom: at, CreatedAt: at, UpdatedAt: at}
		if err := st.WriteMemoryV2(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	return old
}

func TestMarshalHandoffKeepsOldConfirmedMemoryUnderNewerRows(t *testing.T) {
	rt := browserContextRuntime(t)
	ctx := t.Context()
	base := time.Now().UTC().Add(-time.Hour)
	goal := model.GoalContract{ID: "GOAL-handoff-window", SessionID: "session-handoff-window", Revision: 1, DesiredOutcome: "Ship the report command",
		Risk: model.R1, AuthoritySource: "operator:test", Confirmation: model.ConfirmationApproved, CreatedAt: base, UpdatedAt: base}
	if err := rt.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	old := writeOldConfirmedUnderNewerRows(t, rt.Store(), rt.ProjectID())
	h, ok, err := rt.MarshalGoalHandoff(ctx, goal.SessionID)
	if err != nil || !ok {
		t.Fatalf("handoff: ok=%v err=%v", ok, err)
	}
	if !strings.Contains(strings.Join(h.ProjectMemory, "\n"), old.ID) {
		t.Fatalf("handoff dropped the old confirmed decision: %q", h.ProjectMemory)
	}
}
