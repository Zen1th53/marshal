package app

import (
	"fmt"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestHostProposalReceiptJournalSharesWriterAndBoundsHistory(t *testing.T) {
	r := architectureServerRuntime(t)
	ctx := t.Context()
	receipt := marshal.RefusalReceipt{Code: marshal.RefusalCodeParseInvalid, Message: "invalid proposal", Effects: marshal.EffectsNone}
	// Independent clients can finish requests concurrently without losing index entries.
	var writers sync.WaitGroup
	for i := 0; i < 16; i++ {
		writers.Add(1)
		go func(i int) {
			defer writers.Done()
			if err := r.SaveProposalRefusalReceipt(ctx, fmt.Sprintf("concurrent-%d", i), receipt); err != nil {
				t.Error(err)
			}
		}(i)
	}
	writers.Wait()
	for i := 0; i < 16; i++ {
		if _, ok := r.LoadProposalRefusalReceipt(ctx, fmt.Sprintf("concurrent-%d", i)); !ok {
			t.Fatalf("lost concurrent receipt %d", i)
		}
	}
	for i := 0; i < maxProposalRefusalReceipts+5; i++ {
		if err := r.SaveProposalRefusalReceipt(ctx, fmt.Sprintf("bounded-%d", i), receipt); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 16; i++ {
		if _, ok := r.LoadProposalRefusalReceipt(ctx, fmt.Sprintf("concurrent-%d", i)); ok {
			t.Fatalf("old receipt %d retained", i)
		}
	}
	for i := 0; i < maxProposalRefusalReceipts+5; i++ {
		saved, ok := r.LoadProposalRefusalReceipt(ctx, fmt.Sprintf("bounded-%d", i))
		if ok != (i >= 5) {
			t.Fatalf("receipt %d retained=%v", i, ok)
		}
		if ok && (saved.Code != receipt.Code || saved.Message != receipt.Message) {
			t.Fatalf("receipt changed: %+v", saved)
		}
	}
	// Updating a receipt refreshes its position without consuming another entry.
	if err := r.SaveProposalRefusalReceipt(ctx, "bounded-5", receipt); err != nil {
		t.Fatal(err)
	}
	if err := r.SaveProposalRefusalReceipt(ctx, "newest", receipt); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.LoadProposalRefusalReceipt(ctx, "bounded-5"); !ok {
		t.Fatal("updated receipt evicted")
	}
	if _, ok := r.LoadProposalRefusalReceipt(ctx, "bounded-6"); ok {
		t.Fatal("oldest receipt retained after refresh")
	}
}

func TestHostProposalCardJournalPreservesStoredMarkers(t *testing.T) {
	r := architectureServerRuntime(t)
	ctx := t.Context()
	const id = "card:latest:ask"
	const value = "previous-client\t123456789"
	if err := r.store.RecordMarshalProposalMarker(ctx, r.ProjectID(), id, value, "recorded"); err != nil {
		t.Fatal(err)
	}
	got, ok, err := r.ProposalCardMarker(ctx, id)
	if err != nil || !ok || got != value {
		t.Fatalf("legacy marker changed: %q, %v, %v", got, ok, err)
	}
	const answered = "card:ask-answered:digest"
	if err := r.RecordProposalCardMarker(ctx, answered, "", "answered"); err != nil {
		t.Fatal(err)
	}
	got, ok, err = r.store.MarshalProposalMarker(ctx, r.ProjectID(), answered)
	if err != nil || !ok || got != "" {
		t.Fatalf("host marker unavailable to replacement client: %q, %v, %v", got, ok, err)
	}
}
