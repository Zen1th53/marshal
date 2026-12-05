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
// before the brief cap so they cannot crowd out usable ones. The cap holds
// for optional memory only: owner-confirmed decisions, requirements and
// preferences go to the brief's binding section, which counts what it cannot
// show instead of dropping it.
const (
	workerMemoryScanLimit     = 200
	workerMandatoryMemoryScan = 400
	workerMemoryBriefMax      = 10
)

func configureWorkerMemory(*MarshalService, *Runtime) {}

func (s *MarshalService) addWorkerMemory(ctx context.Context, _ string, _ marshal.Run, _ marshal.Task, _ bool, bc *BriefContext) error {
	bc.MandatoryMemory, bc.MandatoryMemoryIDs = "", nil
	if s.Store == nil || s.ProjectID == "" {
		return nil
	}
	now := time.Now().UTC()
	// The owner-confirmed set is read on its own, newest updated first: the
	// newest-created scan alone would drop an old confirmed decision once
	// newer project rows pile up.
	owned, err := s.Store.ListMemoryV2(ctx, store.MemoryQueryFilter{ProjectID: s.ProjectID, Scope: model.ScopeProject, OwnerConfirmed: true, Limit: workerMandatoryMemoryScan})
	if err != nil {
		if s.RecordActivity != nil {
			s.RecordActivity("Owner-confirmed project memory unavailable for this worker brief")
		}
		return nil
	}
	bc.MandatoryMemory, bc.MandatoryMemoryIDs = renderWorkerMandatoryMemory(workerMandatoryMemoryRecords(owned, now), workerMandatoryMemoryBytes)
	bound := map[string]bool{}
	for _, id := range bc.MandatoryMemoryIDs {
		bound[id] = true
	}
	records, err := s.Store.ListMemoryV2(ctx, store.MemoryQueryFilter{ProjectID: s.ProjectID, Scope: model.ScopeProject, Limit: workerMemoryScanLimit})
	if err != nil {
		return nil
	}
	// Other owner-confirmed records (notes, done items, architecture) come
	// first in the optional list so newer unconfirmed rows never crowd them
	// out; store order (newest first) is kept within each group.
	var confirmed, other []model.MemoryRecordV2
	seen := map[string]bool{}
	for _, rec := range append(owned, records...) {
		if seen[rec.ID] || bound[rec.ID] || !rec.WorkerUsable(now) {
			continue
		}
		seen[rec.ID] = true
		// An ACL-restricted record is for its named reader only; session
		// history stays Marshal-only.
		if rec.ACLScope != "" || rec.Scope == string(model.ScopeSession) || rec.Source.Kind == "shared_channel" || rec.IsSessionHistory() {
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
	return nil
}
