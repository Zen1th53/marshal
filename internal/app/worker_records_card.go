package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"syscall"
)

// The question about old worker records: Marshal shows what could be removed,
// and the owner removes it or keeps it. Keeping is remembered for exactly the
// entries shown, so the same records are not asked about again, unless the disk
// gets nearly full: then they are asked about once more.

// keptWorkerRecordsMarker holds the revisions of the entries the owner kept.
// Entries can be off the list for a while, so none is dropped from here.
const keptWorkerRecordsMarker = "card:old-workers:kept"

// keptOnLowDiskMarker holds the revisions the owner kept while the disk was
// nearly full. It ends with that period: see EndLowDiskPeriod.
const keptOnLowDiskMarker = "card:old-workers:kept-low-disk"

// OldWorkerRecordsToDecide is OldWorkerRecords without what the owner kept. It
// is empty in a runtime that does not own the project's lifecycle, because
// that one may not remove anything.
func (r *Runtime) OldWorkerRecordsToDecide(ctx context.Context) ([]OldWorkerRecords, error) {
	return r.workerRecordsNotKept(ctx, keptWorkerRecordsMarker)
}

// OldWorkerRecordsOnLowDisk is OldWorkerRecordsToDecide for a nearly full disk:
// it leaves out only what the owner kept since the disk got nearly full.
func (r *Runtime) OldWorkerRecordsOnLowDisk(ctx context.Context) ([]OldWorkerRecords, error) {
	return r.workerRecordsNotKept(ctx, keptOnLowDiskMarker)
}

func (r *Runtime) workerRecordsNotKept(ctx context.Context, marker string) ([]OldWorkerRecords, error) {
	if r == nil || !r.IsLifecycleOwner() {
		return nil, nil
	}
	list, err := r.OldWorkerRecords(ctx)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	kept, err := r.keptWorkerRecords(ctx, marker)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(e OldWorkerRecords) bool { return slices.Contains(kept, e.Revision) }), nil
}

// WorkerRecordsOnDisk reports whether the records lie on the disk with this
// size. On another one, removing them would not help a full disk.
func (r *Runtime) WorkerRecordsOnDisk(totalBytes uint64) bool {
	if r == nil {
		return false
	}
	var disk syscall.Statfs_t
	return syscall.Statfs(r.layout.Root, &disk) == nil && disk.Blocks*uint64(disk.Bsize) == totalBytes
}

// EndLowDiskPeriod forgets what was kept while the disk was nearly full, so
// that the next time it asks again.
func (r *Runtime) EndLowDiskPeriod(ctx context.Context) error {
	if r == nil || !r.IsLifecycleOwner() {
		return nil
	}
	r.proposalJournalMu.Lock()
	defer r.proposalJournalMu.Unlock()
	return r.store.DeleteMarshalProposalMarker(ctx, r.ProjectID(), keptOnLowDiskMarker)
}

// KeepOldWorkerRecords remembers that the owner wants to keep the entries with
// these revisions. ctx must carry the owner's identity. Nothing is removed.
func (r *Runtime) KeepOldWorkerRecords(ctx context.Context, revisions []string) error {
	return r.keepWorkerRecords(ctx, revisions, keptWorkerRecordsMarker)
}

// KeepOldWorkerRecordsOnLowDisk is KeepOldWorkerRecords for an answer given
// while the disk was nearly full.
func (r *Runtime) KeepOldWorkerRecordsOnLowDisk(ctx context.Context, revisions []string) error {
	return r.keepWorkerRecords(ctx, revisions, keptWorkerRecordsMarker, keptOnLowDiskMarker)
}

func (r *Runtime) keepWorkerRecords(ctx context.Context, revisions []string, markers ...string) error {
	if _, err := r.decisionOwner(ctx); err != nil {
		return err
	}
	if err := r.requireLifecycleOwner(); err != nil {
		return err
	}
	r.proposalJournalMu.Lock()
	defer r.proposalJournalMu.Unlock()
	for _, marker := range markers {
		kept, err := r.keptWorkerRecords(ctx, marker)
		if err != nil {
			return err
		}
		kept = append(kept, revisions...)
		slices.Sort(kept)
		raw, err := json.Marshal(slices.Compact(kept))
		if err != nil {
			return err
		}
		if err := r.store.RecordMarshalProposalMarker(ctx, r.ProjectID(), marker, string(raw), "kept"); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) keptWorkerRecords(ctx context.Context, marker string) ([]string, error) {
	raw, ok, err := r.store.MarshalProposalMarker(ctx, r.ProjectID(), marker)
	if err != nil || !ok {
		return nil, err
	}
	var kept []string
	if err := json.Unmarshal([]byte(raw), &kept); err != nil {
		return nil, fmt.Errorf("read which old worker records you kept: %w", err)
	}
	return kept, nil
}
