package app

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const (
	maxProposalRefusalReceipts   = 256
	proposalRefusalReceiptPrefix = "refusal:receipt:"
	proposalRefusalReceiptIndex  = "refusal:receipt:index"
)

// SaveProposalRefusalReceipt preserves the bounded durable receipt journal.
// Serialization belongs to the runtime so replacement clients share one writer.
func (r *Runtime) SaveProposalRefusalReceipt(ctx context.Context, occurrenceID string, receipt marshal.RefusalReceipt) error {
	r.proposalJournalMu.Lock()
	defer r.proposalJournalMu.Unlock()
	encodedReceipt, err := json.Marshal(receipt.Sanitized())
	if err != nil {
		return err
	}
	markerID, raw := proposalRefusalReceiptPrefix+occurrenceID, string(encodedReceipt)
	var entries []string
	idxRaw, ok, err := r.store.MarshalProposalMarker(ctx, r.ProjectID(), proposalRefusalReceiptIndex)
	if err != nil {
		return err
	}
	if ok && idxRaw != "" {
		if err := json.Unmarshal([]byte(idxRaw), &entries); err != nil {
			entries = nil
		}
	}
	if err := r.store.RecordMarshalProposalMarker(ctx, r.ProjectID(), markerID, raw, "refused"); err != nil {
		return err
	}
	filtered := entries[:0]
	for _, id := range entries {
		if id != markerID {
			filtered = append(filtered, id)
		}
	}
	entries = append(filtered, markerID)
	var errs []error
	if len(entries) > maxProposalRefusalReceipts {
		excess := len(entries) - maxProposalRefusalReceipts
		var keptFailed []string
		for _, evict := range entries[:excess] {
			if err := r.store.DeleteMarshalProposalMarker(ctx, r.ProjectID(), evict); err != nil {
				errs = append(errs, err)
				keptFailed = append(keptFailed, evict)
			}
		}
		entries = append(keptFailed, entries[excess:]...)
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		errs = append(errs, err)
		return errors.Join(errs...)
	}
	if err := r.store.RecordMarshalProposalMarker(ctx, r.ProjectID(), proposalRefusalReceiptIndex, string(encoded), "recorded"); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// LoadProposalRefusalReceipt reads the canonical sanitized receipt.
func (r *Runtime) LoadProposalRefusalReceipt(ctx context.Context, occurrenceID string) (marshal.RefusalReceipt, bool) {
	if occurrenceID == "" || r.store == nil || r.ProjectID() == "" {
		return marshal.RefusalReceipt{}, false
	}
	raw, ok, err := r.store.MarshalProposalMarker(ctx, r.ProjectID(), proposalRefusalReceiptPrefix+occurrenceID)
	if err != nil || !ok || raw == "" {
		return marshal.RefusalReceipt{}, false
	}
	var receipt marshal.RefusalReceipt
	if json.Unmarshal([]byte(raw), &receipt) != nil {
		return marshal.RefusalReceipt{}, false
	}
	return receipt.Sanitized(), true
}

// RecordProposalCardMarker retains card decisions across client replacement.
// Marker identity and values retain the existing durable format.
func (r *Runtime) RecordProposalCardMarker(ctx context.Context, id, value, outcome string) error {
	r.proposalJournalMu.Lock()
	defer r.proposalJournalMu.Unlock()
	return r.store.RecordMarshalProposalMarker(ctx, r.ProjectID(), id, value, outcome)
}

// ProposalCardMarker reads the shared card decision journal.
func (r *Runtime) ProposalCardMarker(ctx context.Context, id string) (string, bool, error) {
	return r.store.MarshalProposalMarker(ctx, r.ProjectID(), id)
}
