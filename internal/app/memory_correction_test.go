package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

// A correction the Marshal saves names the confirmed record it replaces. It
// takes effect only when the owner confirms it: until then the old rule stays
// in force and the pair waits for the owner; the one confirmation retires
// the old record as superseded, never recalled as active again.
func TestConfirmingACorrectionRetiresTheRuleItReplaces(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	old := ownerTestMemory(t, r, "MEM-old-rule", func(m *model.MemoryRecordV2) {
		m.Authority = model.AuthorityOperator
		m.Title, m.Body = "Prices", "Prices are floats."
	})
	if err := r.checkMemoryCorrectionTarget(ctx, old.ID); err != nil {
		t.Fatalf("a confirmed record cannot be corrected: %v", err)
	}
	fix := ownerTestMemory(t, r, "MEM-new-rule", func(m *model.MemoryRecordV2) {
		m.Title, m.Body = "Prices", "All money is integer cents."
		m.ExtMeta[memoryCorrectsKey] = old.ID
	})
	if err := r.checkMemoryCorrectionTarget(ctx, fix.ID); err == nil {
		t.Fatal("an unconfirmed record was accepted as a correction target")
	}
	overview, err := r.store.MemoryOverview(ctx, r.ProjectID(), store.MemoryOverviewLimits{Queue: 10, Recalls: 1})
	if err != nil {
		t.Fatal(err)
	}
	waiting := false
	for _, it := range overview.ConfirmQueue {
		if it.ID == fix.ID && it.Corrects == old.ID {
			waiting = true
		}
	}
	if !waiting {
		t.Fatalf("the Board does not show the correction waiting for the owner: %+v", overview.ConfirmQueue)
	}
	page, err := r.OwnerMemoryList(ctx, MemoryOwnerQuery{View: MemoryOwnerViewAwaiting})
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Corrects != old.ID {
		t.Fatalf("the Web Memory tab does not show the correction waiting: %+v %v", page.Entries, err)
	}
	if still, _ := r.store.GetMemoryV2(ctx, r.ProjectID(), old.ID); still.Lifecycle != model.MemoryDurable {
		t.Fatalf("the old rule changed before the owner confirmed: %s", still.Lifecycle)
	}
	res, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, fix, "confirm-fix"), MemoryConfirmRequest{MemoryID: fix.ID, ExpectedRevision: fix.Revision, ExpectedDigest: fix.ContentDigest})
	if err != nil {
		t.Fatal(err)
	}
	if res.PreviousID != old.ID {
		t.Fatalf("result does not name the corrected record: %+v", res)
	}
	retired, err := r.store.GetMemoryV2(ctx, r.ProjectID(), old.ID)
	if err != nil || retired.Lifecycle != model.MemorySuperseded || len(retired.SupersededBy) != 1 || retired.SupersededBy[0] != fix.ID {
		t.Fatalf("old rule not retired by the confirmation: %+v %v", retired, err)
	}
	confirmed, err := r.store.GetMemoryV2(ctx, r.ProjectID(), fix.ID)
	if err != nil || !model.MemoryOwnerConfirmed(confirmed) || len(confirmed.SupersedesID) != 1 || confirmed.SupersedesID[0] != old.ID {
		t.Fatalf("correction not confirmed as the replacement: %+v %v", confirmed, err)
	}
}
