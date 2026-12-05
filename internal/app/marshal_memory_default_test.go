//go:build governed

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestDefaultWorkerBriefOnlyUsableMemory(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	ctx := t.Context()
	now := time.Now().UTC()
	put := func(id string, lc model.MemoryLifecycle, mod func(*model.MemoryRecordV2)) {
		rec := model.MemoryRecordV2{ID: id, ProjectID: s.ProjectID, Title: id, Body: "body " + id, Kind: model.MemoryKindSemantic, Lifecycle: lc, Authority: model.AuthorityVerified,
			Scope: string(model.ScopeProject), ScopeID: s.ProjectID, Source: model.MemorySource{Kind: "runtime_service", Reference: "ref-" + id}, ObservedAt: now, ValidFrom: now.Add(-time.Hour), CreatedAt: now, UpdatedAt: now}
		if mod != nil {
			mod(&rec)
		}
		if err := s.Store.WriteMemoryV2(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	put("MEM-good-durable", model.MemoryDurable, nil)
	put("MEM-good-verified", model.MemoryVerified, nil)
	for _, lc := range []model.MemoryLifecycle{model.MemoryObserved, model.MemoryCandidate, model.MemoryStale, model.MemoryConflicted, model.MemorySuperseded, model.MemoryTombstoned, model.MemoryRejected} {
		put("MEM-bad-"+string(lc), lc, nil)
	}
	put("MEM-bad-supersededby", model.MemoryDurable, func(r *model.MemoryRecordV2) { r.SupersededBy = []string{"MEM-good-durable"} })
	put("MEM-bad-conflictids", model.MemoryDurable, func(r *model.MemoryRecordV2) { r.ConflictIDs = []string{"MEM-good-durable"} })
	past := now.Add(-time.Minute)
	put("MEM-bad-expired", model.MemoryDurable, func(r *model.MemoryRecordV2) { r.ValidTo = &past })

	var bc BriefContext
	if err := s.addWorkerMemory(ctx, "run", marshal.Run{}, marshal.Task{}, true, &bc); err != nil {
		t.Fatal(err)
	}
	if len(bc.Memory) != 2 {
		t.Fatalf("want exactly the durable and verified rows, got %d: %+v", len(bc.Memory), bc.Memory)
	}
	for _, m := range bc.Memory {
		if m.ID != "MEM-good-durable" && m.ID != "MEM-good-verified" {
			t.Fatalf("unusable memory reached worker brief: %s (%s)", m.ID, m.Lifecycle)
		}
		if m.Source.Reference != "ref-"+m.ID {
			t.Fatalf("provenance lost for %s: %+v", m.ID, m.Source)
		}
	}
}

func TestDefaultWorkerBriefUnusableRowsDoNotCrowdOutUsable(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	ctx := t.Context()
	base := time.Now().UTC()
	write := func(id string, lc model.MemoryLifecycle, at time.Time) {
		rec := model.MemoryRecordV2{ID: id, ProjectID: s.ProjectID, Title: id, Body: id, Kind: model.MemoryKindSemantic, Lifecycle: lc, Authority: model.AuthorityVerified,
			Scope: string(model.ScopeProject), ScopeID: s.ProjectID, Source: model.MemorySource{Kind: "runtime_service", Reference: id}, ObservedAt: at, ValidFrom: at, CreatedAt: at, UpdatedAt: at}
		if err := s.Store.WriteMemoryV2(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	write("MEM-old-usable", model.MemoryDurable, base.Add(-time.Hour))
	for i := 0; i < 15; i++ {
		write("MEM-new-cand-"+string(rune('a'+i)), model.MemoryCandidate, base.Add(time.Duration(i)*time.Second))
	}
	var bc BriefContext
	if err := s.addWorkerMemory(ctx, "run", marshal.Run{}, marshal.Task{}, true, &bc); err != nil {
		t.Fatal(err)
	}
	if len(bc.Memory) != 1 || bc.Memory[0].ID != "MEM-old-usable" {
		t.Fatalf("usable row crowded out by newer candidates: %+v", bc.Memory)
	}
}

// Owner-confirmed memory comes first, so the brief cap never drops it for
// newer unconfirmed records.
func TestDefaultWorkerBriefPutsOwnerConfirmedMemoryFirst(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	ctx := t.Context()
	base := time.Now().UTC()
	write := func(id string, authority model.MemoryAuthority, at time.Time) {
		rec := model.MemoryRecordV2{ID: id, ProjectID: s.ProjectID, Title: id, Body: id, Kind: model.MemoryKindSemantic, Lifecycle: model.MemoryDurable, Authority: authority,
			Scope: string(model.ScopeProject), ScopeID: s.ProjectID, Source: model.MemorySource{Kind: "runtime_service", Reference: id}, ObservedAt: at, ValidFrom: at.Add(-time.Hour), CreatedAt: at, UpdatedAt: at}
		if err := s.Store.WriteMemoryV2(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	write("MEM-old-confirmed", model.AuthorityOperator, base.Add(-time.Hour))
	write("MEM-old-decision", model.AuthorityOperator, base.Add(-2*time.Hour))
	if _, err := s.Store.UpdateMemory(ctx, s.ProjectID, "MEM-old-decision", 0, func(m *model.MemoryRecordV2) error {
		m.ExtMeta = map[string]any{model.MemoryExtMetaCategory: string(model.MemoryCategoryDecision)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < workerMemoryBriefMax+2; i++ {
		write("MEM-new-agent-"+string(rune('a'+i)), model.AuthorityAgent, base.Add(time.Duration(i)*time.Second))
	}
	var bc BriefContext
	if err := s.addWorkerMemory(ctx, "run", marshal.Run{}, marshal.Task{}, true, &bc); err != nil {
		t.Fatal(err)
	}
	if len(bc.Memory) != workerMemoryBriefMax || bc.Memory[0].ID != "MEM-old-confirmed" {
		t.Fatalf("owner-confirmed memory not first: %d records, first %s", len(bc.Memory), bc.Memory[0].ID)
	}
	// A confirmed decision binds: it is in the binding section, not in the
	// capped optional list. A confirmed note is first among the optional.
	if len(bc.MandatoryMemoryIDs) != 1 || bc.MandatoryMemoryIDs[0] != "MEM-old-decision" {
		t.Fatalf("binding section %v", bc.MandatoryMemoryIDs)
	}
	brief := MarshalTaskBrief(marshal.Task{PlanTaskID: "T1"}, bc)
	if confirmed, recalled := strings.Index(brief, workerMandatoryMemoryHeader), strings.Index(brief, "Recalled project memory"); confirmed < 0 || recalled < confirmed || !strings.Contains(brief[confirmed:recalled], "MEM-old-decision") || strings.Contains(brief[confirmed:recalled], "MEM-old-confirmed") {
		t.Fatalf("only binding owner-confirmed memory renders under its own header first:\n%s", brief)
	}
}
