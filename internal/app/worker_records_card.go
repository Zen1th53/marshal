package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

// The question about old worker records: Marshal shows what could be removed,
// and the owner removes it or keeps it. Keeping is remembered for exactly the
// entries shown, so the same records are not asked about again.

// keptWorkerRecordsMarker holds the revisions of the entries the owner kept.
// Entries can be off the list for a while, so none is dropped from here.
const keptWorkerRecordsMarker = "card:old-workers:kept"

// OldWorkerRecordsToDecide is OldWorkerRecords without what the owner kept. It
// is empty in a runtime that does not own the project's lifecycle, because
// that one may not remove anything.
func (r *Runtime) OldWorkerRecordsToDecide(ctx context.Context) ([]OldWorkerRecords, error) {
	if r == nil || !r.IsLifecycleOwner() {
		return nil, nil
	}
	list, err := r.OldWorkerRecords(ctx)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	kept, err := r.keptWorkerRecords(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(e OldWorkerRecords) bool { return slices.Contains(kept, e.Revision) }), nil
}

// KeepOldWorkerRecords remembers that the owner wants to keep the entries with
// these revisions. ctx must carry the owner's identity. Nothing is removed.
func (r *Runtime) KeepOldWorkerRecords(ctx context.Context, revisions []string) error {
	if _, err := r.decisionOwner(ctx); err != nil {
		return err
	}
	if err := r.requireLifecycleOwner(); err != nil {
		return err
	}
	r.proposalJournalMu.Lock()
	defer r.proposalJournalMu.Unlock()
	kept, err := r.keptWorkerRecords(ctx)
	if err != nil {
		return err
	}
	kept = append(kept, revisions...)
	slices.Sort(kept)
	raw, err := json.Marshal(slices.Compact(kept))
	if err != nil {
		return err
	}
	return r.store.RecordMarshalProposalMarker(ctx, r.ProjectID(), keptWorkerRecordsMarker, string(raw), "kept")
}

func (r *Runtime) keptWorkerRecords(ctx context.Context) ([]string, error) {
	raw, ok, err := r.store.MarshalProposalMarker(ctx, r.ProjectID(), keptWorkerRecordsMarker)
	if err != nil || !ok {
		return nil, err
	}
	var kept []string
	if err := json.Unmarshal([]byte(raw), &kept); err != nil {
		return nil, fmt.Errorf("read which old worker records you kept: %w", err)
	}
	return kept, nil
}
