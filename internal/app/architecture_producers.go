package app

import (
	"context"
	"time"

	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func (r *Runtime) persistArchitectureFindings(ctx context.Context, findings []aw.Finding) error {
	if r == nil || r.store == nil || len(findings) == 0 {
		return nil
	}
	return r.ingestArchitectureFindings(ctx, findings)
}

// architectureManualDrift names the delivery of drift a Manual run recorded;
// the Board flags such findings until the owner closes them.
const architectureManualDrift = "manual-drift"

// observeArchitectureReview records a reviewer's architecture mismatches. A
// Manual run's are recorded as Manual drift, so the Board flags them; they
// are never returned.
func (s *MarshalService) observeArchitectureReview(ctx context.Context, run marshal.Run, t marshal.Task, h marshal.HandIn, review marshal.Review) error {
	if s == nil || s.runtime == nil {
		return nil
	}
	findings := aw.Reviewer(review.ArchitectureMismatches)
	kind := "review"
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		kind = architectureManualDrift
	}
	p := aw.Provenance{Delivery: aw.StableID(kind, t.PlanTaskID+"\x00"+h.ResultCommit+"\x00"+review.Reviewer), Commit: h.ResultCommit, Task: t.PlanTaskID, Reviewer: review.Reviewer}
	err := s.runtime.persistArchitectureFindings(ctx, aw.WithProvenance(findings, p))
	if s.defersArchitecture(ctx, run) {
		return nil
	}
	return err
}

func designReviewObservations(receipt marshal.DesignReviewReceipt) []aw.Finding {
	return aw.DesignReview(receipt.Findings, aw.Provenance{Delivery: aw.StableID("design", receipt.SessionID+"\x00"+receipt.DraftDigest), ObservedAt: receipt.ReviewedAt.UTC().Format(time.RFC3339Nano), Session: receipt.SessionID, DraftDigest: receipt.DraftDigest})
}
