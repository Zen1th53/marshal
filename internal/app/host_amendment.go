package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

type pendingHostAmendment struct {
	Digest, Reason string
	Revision       int64
	Draft          MarshalDraft
}

func loadPendingAmendment(ctx context.Context, s *MarshalService, id string) (pendingHostAmendment, error) {
	raw, found, err := s.Store.MarshalProposalMarker(ctx, s.ProjectID, "host:amend:"+id)
	if err != nil {
		return pendingHostAmendment{}, err
	}
	if !found {
		return pendingHostAmendment{}, model.ErrNotFound
	}
	var pending pendingHostAmendment
	if err := json.Unmarshal([]byte(raw), &pending); err != nil {
		return pending, err
	}
	return pending, nil
}

func (h *ExecutionHost) savePendingAmendment(ctx context.Context, s *MarshalService, id, reason string, draft MarshalDraft, revision int64) error {
	_, current, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if current != revision {
		return model.ErrConflict
	}
	pending := pendingHostAmendment{Reason: reason, Revision: revision, Draft: draft}
	data, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	pending.Digest = fmt.Sprintf("%x", sha256.Sum256(data))
	data, err = json.Marshal(pending)
	if err != nil {
		return err
	}
	return s.Store.RecordMarshalProposalMarker(ctx, s.ProjectID, "host:amend:"+id, string(data), "pending")
}

func (h *ExecutionHost) decidePendingAmendment(ctx context.Context, s *MarshalService, id string, op control.MarshalAmendDecide, revision int64) (marshal.Run, error) {
	run, current, err := s.load(ctx, id)
	if err != nil {
		return run, err
	}
	pending, err := loadPendingAmendment(ctx, s, id)
	if err != nil {
		return run, err
	}
	if pending.Digest != op.Digest || current != revision || (op.Approve && pending.Revision != revision) {
		return run, model.ErrConflict
	}
	if op.Approve {
		run, err = s.ApplyAmendDraftBound(ctx, id, pending.Reason, pending.Draft, 0, revision)
		if err != nil {
			return run, err
		}
	}
	// A crash after applying but before removal leaves a stale proposal. Revision
	// binding prevents a second application; no receipt grants plan approval.
	err = s.Store.DeleteMarshalProposalMarker(context.WithoutCancel(ctx), s.ProjectID, "host:amend:"+id)
	return run, err
}
