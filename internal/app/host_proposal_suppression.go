package app

import (
	"context"
	"encoding/json"
	"errors"
)

const (
	maxProposalSuppressionEntries = 256
	proposalSuppressionIndex      = "refusal:suppression:index"
)

type proposalSuppressionIndexEntry struct {
	MarkerID string `json:"markerId"`
	RunID    string `json:"runId"`
	Target   string `json:"target"`
}

// LoadProposalSuppression reads the durable record shared by terminal clients.
func (r *Runtime) LoadProposalSuppression(ctx context.Context, markerID string) (string, bool, error) {
	return r.store.MarshalProposalMarker(ctx, r.ProjectID(), markerID)
}

// SaveProposalSuppression serializes index maintenance and the refusal audit
// with all other host journal writers. Existing marker formats are preserved.
func (r *Runtime) SaveProposalSuppression(ctx context.Context, markerID, runID, target string, record json.RawMessage, outcome string, audit map[string]any) error {
	r.proposalJournalMu.Lock()
	defer r.proposalJournalMu.Unlock()
	indexErr := r.updateProposalSuppressionIndexLocked(ctx, markerID, runID, target)
	journalErr := r.RecordProposalRefusal(ctx, markerID, record, outcome, audit)
	return errors.Join(indexErr, journalErr)
}

func (r *Runtime) updateProposalSuppressionIndexLocked(ctx context.Context, markerID, runID, target string) error {
	if r.store == nil || r.ProjectID() == "" {
		return nil
	}
	var entries []proposalSuppressionIndexEntry
	raw, ok, err := r.store.MarshalProposalMarker(ctx, r.ProjectID(), proposalSuppressionIndex)
	if err != nil {
		return err
	}
	if ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &entries); err != nil {
			return err
		}
	}
	found := false
	changed := false
	for i := range entries {
		if entries[i].MarkerID == markerID {
			if entries[i].RunID != runID || entries[i].Target != target {
				entries[i].RunID = runID
				entries[i].Target = target
				changed = true
			}
			found = true
			break
		}
	}
	if !found {
		entries = append(entries, proposalSuppressionIndexEntry{MarkerID: markerID, RunID: runID, Target: target})
		changed = true
	}
	var errs []error
	if len(entries) > maxProposalSuppressionEntries {
		excess := len(entries) - maxProposalSuppressionEntries
		var keptFailed []proposalSuppressionIndexEntry
		for _, evict := range entries[:excess] {
			if err := r.store.DeleteMarshalProposalMarker(ctx, r.ProjectID(), evict.MarkerID); err != nil {
				errs = append(errs, err)
				keptFailed = append(keptFailed, evict)
				continue
			}
			changed = true
		}
		entries = append(keptFailed, entries[excess:]...)
	}
	if changed {
		encoded, err := json.Marshal(entries)
		if err != nil {
			errs = append(errs, err)
			return errors.Join(errs...)
		}
		if err := r.store.RecordMarshalProposalMarker(ctx, r.ProjectID(), proposalSuppressionIndex, string(encoded), "recorded"); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ResetProposalSuppression removes only the selected run and target, including
// cached markers absent from the durable index after a failed earlier write.
func (r *Runtime) ResetProposalSuppression(ctx context.Context, runID, target string, cached []string) error {
	r.proposalJournalMu.Lock()
	defer r.proposalJournalMu.Unlock()
	matches := func(id, tgt string) bool { return id == runID && (target == "" || tgt == "" || tgt == target) }
	deleteOrder := append([]string(nil), cached...)
	deleteSet := make(map[string]struct{}, len(cached))
	for _, id := range cached {
		deleteSet[id] = struct{}{}
	}

	var errs []error
	var entries []proposalSuppressionIndexEntry
	indexLoaded := false
	raw, ok, err := r.store.MarshalProposalMarker(ctx, r.ProjectID(), proposalSuppressionIndex)
	if err != nil {
		errs = append(errs, err)
	} else if ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &entries); err != nil {
			errs = append(errs, err)
		} else {
			indexLoaded = true
			for _, entry := range entries {
				if matches(entry.RunID, entry.Target) {
					if _, exists := deleteSet[entry.MarkerID]; !exists {
						deleteSet[entry.MarkerID] = struct{}{}
						deleteOrder = append(deleteOrder, entry.MarkerID)
					}
				}
			}
		}
	}
	failedDeletes := map[string]struct{}{}
	for _, id := range deleteOrder {
		if err := r.store.DeleteMarshalProposalMarker(ctx, r.ProjectID(), id); err != nil {
			errs = append(errs, err)
			failedDeletes[id] = struct{}{}
		}
	}
	if indexLoaded {
		kept := entries[:0]
		changed := false
		for _, entry := range entries {
			if matches(entry.RunID, entry.Target) {
				if _, failed := failedDeletes[entry.MarkerID]; !failed {
					changed = true
					continue
				}
			}
			kept = append(kept, entry)
		}
		if changed {
			updated, err := json.Marshal(kept)
			if err != nil {
				errs = append(errs, err)
			} else if err := r.store.RecordMarshalProposalMarker(ctx, r.ProjectID(), proposalSuppressionIndex, string(updated), "recorded"); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}
