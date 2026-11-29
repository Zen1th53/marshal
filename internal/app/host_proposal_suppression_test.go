package app

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
)

func TestHostProposalSuppressionSharesIndexAndResetsExactScope(t *testing.T) {
	r := architectureServerRuntime(t)
	ctx := t.Context()
	var writers sync.WaitGroup
	for i := 0; i < 16; i++ {
		writers.Add(1)
		go func(i int) {
			defer writers.Done()
			id := fmt.Sprintf("refusal:suppression:concurrent-%d", i)
			if err := r.SaveProposalSuppression(ctx, id, "run", fmt.Sprint(i%2), json.RawMessage(`{"count":1}`), "refused", nil); err != nil {
				t.Error(err)
			}
		}(i)
	}
	writers.Wait()
	if err := r.SaveProposalSuppression(ctx, "refusal:suppression:other-run", "other", "0", json.RawMessage(`{"count":2}`), "refused", nil); err != nil {
		t.Fatal(err)
	}
	// A record missing from the index can remain after a failed index write.
	if err := r.store.RecordMarshalProposalMarker(ctx, r.ProjectID(), "refusal:suppression:cached", `{"count":3}`, "refused"); err != nil {
		t.Fatal(err)
	}
	if err := r.ResetProposalSuppression(ctx, "run", "0", []string{"refusal:suppression:cached"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16; i++ {
		_, ok, err := r.LoadProposalSuppression(ctx, fmt.Sprintf("refusal:suppression:concurrent-%d", i))
		if err != nil || ok != (i%2 == 1) {
			t.Fatalf("scope %d retained=%v: %v", i, ok, err)
		}
	}
	if _, ok, err := r.LoadProposalSuppression(ctx, "refusal:suppression:cached"); err != nil || ok {
		t.Fatalf("cached marker retained=%v: %v", ok, err)
	}
	if _, ok, err := r.LoadProposalSuppression(ctx, "refusal:suppression:other-run"); err != nil || !ok {
		t.Fatalf("unrelated run retained=%v: %v", ok, err)
	}
	raw, ok, err := r.store.MarshalProposalMarker(ctx, r.ProjectID(), proposalSuppressionIndex)
	var entries []proposalSuppressionIndexEntry
	if err != nil || !ok || json.Unmarshal([]byte(raw), &entries) != nil || len(entries) != 9 {
		t.Fatalf("shared index lost entries: %s, %v", raw, err)
	}
	if err := r.ResetProposalSuppression(ctx, "run", "", nil); err != nil {
		t.Fatal(err)
	}
	raw, _, err = r.store.MarshalProposalMarker(ctx, r.ProjectID(), proposalSuppressionIndex)
	if err != nil || json.Unmarshal([]byte(raw), &entries) != nil || len(entries) != 1 || entries[0].RunID != "other" {
		t.Fatalf("run reset changed unrelated scope: %s, %v", raw, err)
	}
}

func TestHostProposalSuppressionBoundsDurableHistory(t *testing.T) {
	r := architectureServerRuntime(t)
	ctx := t.Context()
	for i := 0; i < maxProposalSuppressionEntries+5; i++ {
		if err := r.SaveProposalSuppression(ctx, fmt.Sprintf("refusal:suppression:%d", i), "run", "", json.RawMessage(`{"count":1}`), "refused", nil); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < maxProposalSuppressionEntries+5; i++ {
		raw, ok, err := r.LoadProposalSuppression(ctx, fmt.Sprintf("refusal:suppression:%d", i))
		if err != nil || ok != (i >= 5) || (ok && raw != `{"count":1}`) {
			t.Fatalf("marker %d retained=%v, record=%s: %v", i, ok, raw, err)
		}
	}
}
