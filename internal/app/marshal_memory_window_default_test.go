//go:build governed

package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// A governed worker brief keeps an old owner-confirmed decision however many
// newer project rows exist.
func TestGovernedWorkerMemoryKeepsOldConfirmedUnderNewerRows(t *testing.T) {
	r, _ := memoryOperatorRuntime(t)
	old := writeOldConfirmedUnderNewerRows(t, r.store, r.ProjectID())
	s := &MarshalService{Store: r.store, ProjectID: r.ProjectID()}
	var bc BriefContext
	if err := s.addWorkerMemory(t.Context(), "", marshal.Run{}, marshal.Task{}, false, &bc); err != nil {
		t.Fatal(err)
	}
	if len(bc.MandatoryMemoryIDs) != 1 || bc.MandatoryMemoryIDs[0] != old.ID || !strings.Contains(bc.MandatoryMemory, "OLD-CONFIRMED-DECISION") {
		t.Fatalf("governed worker brief dropped the old confirmed decision: %q %v", bc.MandatoryMemory, bc.MandatoryMemoryIDs)
	}
}

// Governed: owner-confirmed decisions, requirements and preferences go to the
// binding section, past the optional cap of 10 and with a count for what does
// not fit; a confirmed note is optional context, and an ACL-restricted record
// reaches no brief.
func TestGovernedWorkerMemoryBindsConfirmedPastTheOptionalCap(t *testing.T) {
	r, _ := memoryOperatorRuntime(t)
	now := time.Now().UTC()
	write := func(id string, authority model.MemoryAuthority, category model.MemoryCategory, edit func(*model.MemoryRecordV2)) {
		rec := model.MemoryRecordV2{ID: id, ProjectID: r.ProjectID(), Kind: category.Kind(), Lifecycle: model.MemoryDurable, Confidence: model.ConfidenceInferred, Authority: authority,
			Title: "Title " + id, Body: "Body " + id, Scope: "project", ScopeID: r.ProjectID(), Source: model.MemorySource{Kind: "live_mcp", Reference: "marshal"},
			ExtMeta: map[string]any{model.MemoryExtMetaCategory: string(category)}, ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now}
		if edit != nil {
			edit(&rec)
		}
		if err := r.store.WriteMemoryV2(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 12; i++ {
		write(fmt.Sprintf("MEM-bind-%02d", i), model.AuthorityOperator, model.MemoryCategoryRequirement, nil)
	}
	write("MEM-confirmed-note", model.AuthorityOperator, model.MemoryCategoryNote, nil)
	write("MEM-acl-decision", model.AuthorityOperator, model.MemoryCategoryDecision, func(m *model.MemoryRecordV2) { m.ACLScope = "someone" })
	write("MEM-acl-agent", model.AuthorityAgent, model.MemoryCategoryNote, func(m *model.MemoryRecordV2) { m.ACLScope = "someone" })
	s := &MarshalService{Store: r.store, ProjectID: r.ProjectID()}
	var bc BriefContext
	if err := s.addWorkerMemory(t.Context(), "", marshal.Run{}, marshal.Task{}, false, &bc); err != nil {
		t.Fatal(err)
	}
	if len(bc.MandatoryMemoryIDs) != 12 {
		t.Fatalf("binding section names %d of 12 confirmed requirements", len(bc.MandatoryMemoryIDs))
	}
	brief := MarshalTaskBrief(marshal.Task{PlanTaskID: "T1", Title: "t"}, bc)
	for _, id := range bc.MandatoryMemoryIDs {
		if !strings.Contains(brief, id) {
			t.Fatalf("binding entry %s missing from the brief", id)
		}
	}
	if strings.Contains(brief, "ACL") || strings.Contains(brief, "MEM-acl") {
		t.Fatalf("ACL-restricted memory reached the brief:\n%s", brief)
	}
	noteAt, recalledAt := strings.Index(brief, "Title MEM-confirmed-note"), strings.Index(brief, "Recalled project memory (for context")
	if noteAt < 0 || recalledAt < 0 || noteAt < recalledAt {
		t.Fatalf("a confirmed note is not optional context:\n%s", brief)
	}
}
