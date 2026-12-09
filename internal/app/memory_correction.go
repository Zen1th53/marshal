package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/model"
)

// memoryCorrectsKey names, in an agent-saved record, the confirmed record it
// corrects. The correction takes effect only when the owner confirms the new
// record; that one confirmation retires the old record as superseded.
const memoryCorrectsKey = "corrects"

// checkMemoryCorrectionTarget accepts only an active owner-confirmed record
// of this project as the record a correction replaces.
func (r *Runtime) checkMemoryCorrectionTarget(ctx context.Context, id string) error {
	if r == nil || r.store == nil {
		return model.ErrUnavailable
	}
	if !strings.HasPrefix(id, "MEM-") || len(id) > 128 {
		return fmt.Errorf("%w: corrects must name a confirmed memory record (MEM-…)", model.ErrInvalid)
	}
	old, err := r.store.GetMemoryV2(ctx, r.ProjectID(), id)
	if err != nil {
		return fmt.Errorf("%w: corrects names %s, which is not a memory record of this project", model.ErrInvalid, id)
	}
	if !model.MemoryOwnerConfirmed(old) || len(old.SupersededBy) > 0 {
		return fmt.Errorf("%w: corrects names %s, which is not an active record the owner confirmed; save the rule as a new record instead", model.ErrInvalid, id)
	}
	return nil
}

// memoryCorrectionOf is the confirmed record rec corrects, when rec names one
// that is still active; empty otherwise.
func (r *Runtime) memoryCorrectionOf(ctx context.Context, rec model.MemoryRecordV2) string {
	id, _ := rec.ExtMeta[memoryCorrectsKey].(string)
	if id == "" || id == rec.ID || r.checkMemoryCorrectionTarget(ctx, id) != nil {
		return ""
	}
	return id
}

// retireCorrectedMemory marks old superseded by the confirmed correction
// newID, so it is never recalled as active again.
func (r *Runtime) retireCorrectedMemory(ctx context.Context, oldID, newID string) error {
	old, err := r.store.GetMemoryV2(ctx, r.ProjectID(), oldID)
	if err != nil {
		return err
	}
	_, err = r.store.UpdateMemory(ctx, r.ProjectID(), oldID, old.Revision, func(m *model.MemoryRecordV2) error {
		m.Lifecycle = model.MemorySuperseded
		for _, id := range m.SupersededBy {
			if id == newID {
				return nil
			}
		}
		m.SupersededBy = append(m.SupersededBy, newID)
		return nil
	})
	return err
}
