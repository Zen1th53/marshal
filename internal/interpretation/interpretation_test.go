package interpretation_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/interpretation"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestUserCorrectionCreatesGoalV2AndInvalidatesClaims(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "marshal_invalidator.db")

	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}
	defer st.Close()

	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migration failed: %v", err)
	}

	goalV1 := model.GoalContract{
		ID:                 "goal-inv-1",
		SessionID:          "sess-inv-1",
		Revision:           1,
		DesiredOutcome:     "Refactor database storage layer",
		Risk:               model.R2,
		AuthoritySource:    "operator",
		UnderstandingState: model.GoalNeedsInput,
		UnresolvedDecisions: []model.UnresolvedDecision{
			{
				ID:           "dec-rewrite-or-inplace",
				Question:     "Do you want a full replacement/rewrite or an in-place modification?",
				Impact:       "Rewrites risk discarding uncommitted or existing working architecture",
				Options:      []string{"In-place modification", "Full rewrite"},
				RequiresUser: true,
			},
		},
	}

	if err := st.SaveGoalContract(ctx, goalV1, 0); err != nil {
		t.Fatalf("save goal v1 failed: %v", err)
	}

	// Prior critical claim created under v1
	priorClaim := model.Claim{
		ID:             "claim-storage-v1",
		GoalID:         goalV1.ID,
		GoalRevision:   1,
		Subject:        "New rewrite schema satisfies performance limits",
		NormalizedText: "new rewrite schema satisfies performance limits",
		Criticality:    model.CriticalityBlocker,
		State:          model.ClaimStateSupported,
		Scope:          "internal/store",
		Author:         model.AuthorProvenance{AgentID: "agent-dev", Harness: "codex"},
		CreatedAt:      time.Now().UTC(),
	}
	if err := st.SaveClaim(ctx, priorClaim); err != nil {
		t.Fatalf("save claim failed: %v", err)
	}

	// Apply user correction choosing "In-place modification"
	invalidator := interpretation.NewInvalidator(st)
	actor := model.AuthorProvenance{AgentID: "operator-user"}

	res, err := invalidator.ApplyCorrection(ctx, goalV1, "dec-rewrite-or-inplace", "In-place modification", actor)
	if err != nil {
		t.Fatalf("ApplyCorrection failed: %v", err)
	}

	if res.UpdatedGoal.Revision != 2 {
		t.Fatalf("expected Goal revision 2, got %d", res.UpdatedGoal.Revision)
	}
	if res.UpdatedGoal.UnderstandingState != model.GoalReady {
		t.Fatalf("expected UnderstandingState READY after user clarification, got %v", res.UpdatedGoal.UnderstandingState)
	}
	if len(res.InvalidatedClaimIDs) != 1 || res.InvalidatedClaimIDs[0] != "claim-storage-v1" {
		t.Fatalf("expected claim-storage-v1 to be invalidated, got %v", res.InvalidatedClaimIDs)
	}

	// Verify in store that claim is now INVALIDATED
	updatedClaim, err := st.GetClaim(ctx, "claim-storage-v1")
	if err != nil {
		t.Fatalf("GetClaim failed: %v", err)
	}
	if updatedClaim.State != model.ClaimStateInvalidated {
		t.Fatalf("expected claim to be INVALIDATED in store, got %v", updatedClaim.State)
	}
}
