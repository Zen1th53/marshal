//go:build governed

package app

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

// workerMemoryScanLimit bounds the rows examined; unusable rows are skipped
// before the brief cap so they cannot crowd out usable ones.
const (
	workerMemoryScanLimit = 200
	workerMemoryBriefMax  = 10
)

func configureWorkerMemory(*MarshalService, *Runtime) {}

func (s *MarshalService) addWorkerMemory(ctx context.Context, _ string, _ marshal.Run, _ marshal.Task, _ bool, bc *BriefContext) error {
	if s.Store != nil && s.ProjectID != "" {
		// The owner-confirmed set is read on its own, newest updated first:
		// the newest-created scan alone would drop an old confirmed decision
		// once newer project rows pile up.
		owned, err := s.Store.ListMemoryV2(ctx, store.MemoryQueryFilter{ProjectID: s.ProjectID, Scope: model.ScopeProject, OwnerConfirmed: true, Limit: workerMemoryScanLimit})
		var records []model.MemoryRecordV2
		if err == nil {
			records, err = s.Store.ListMemoryV2(ctx, store.MemoryQueryFilter{ProjectID: s.ProjectID, Scope: model.ScopeProject, Limit: workerMemoryScanLimit})
		}
		now := time.Now().UTC()
		if err == nil {
			// Owner-confirmed records come first so the brief cap never
			// drops them for newer unconfirmed ones; store order (newest
			// first) is kept within each group.
			var confirmed, other []model.MemoryRecordV2
			seen := map[string]bool{}
			for _, rec := range append(owned, records...) {
				if seen[rec.ID] {
					continue
				}
				seen[rec.ID] = true
				if !rec.WorkerUsable(now) {
					continue
				}
				if rec.Scope == string(model.ScopeSession) || rec.Source.Kind == "shared_channel" || rec.IsSessionHistory() {
					continue
				}
				if model.MemoryOwnerConfirmed(rec) {
					confirmed = append(confirmed, rec)
				} else {
					other = append(other, rec)
				}
			}
			for _, rec := range append(confirmed, other...) {
				if len(bc.Memory) >= workerMemoryBriefMax {
					break
				}
				bc.Memory = append(bc.Memory, rec)
			}
		}
	}
	return nil
}
