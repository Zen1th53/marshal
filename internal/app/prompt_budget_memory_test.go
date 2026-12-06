package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

func budgetMemoryRecord(id string, authority model.MemoryAuthority, category model.MemoryCategory, body string, at time.Time) model.MemoryRecordV2 {
	return model.MemoryRecordV2{ID: id, Title: "title " + id, Body: body, Kind: category.Kind(), Lifecycle: model.MemoryDurable, Authority: authority,
		Scope: string(model.ScopeProject), ScopeID: "PROJECT-budget", Source: model.MemorySource{Kind: "live_mcp", Reference: "marshal"},
		ExtMeta: map[string]any{model.MemoryExtMetaCategory: string(category)}, ObservedAt: at, ValidFrom: at.Add(-time.Hour), CreatedAt: at, UpdatedAt: at}
}

func TestWorkerBriefKeepsMandatoryMemoryUnderCap(t *testing.T) {
	now := time.Now().UTC()
	task := marshal.Task{PlanTaskID: "T1", Title: "Cache responses", Instructions: "Wrap the handler.", Criteria: []string{"responses are cached"}}
	mandatory, ids := renderWorkerMandatoryMemory(workerMandatoryMemoryRecords([]model.MemoryRecordV2{
		budgetMemoryRecord("MEM-must", model.AuthorityOperator, model.MemoryCategoryRequirement, "MANDATORY-REQUIREMENT-BODY", now),
	}, now), workerMandatoryMemoryBytes)
	if len(ids) != 1 || !strings.HasPrefix(mandatory, workerMandatoryMemoryHeader) || !strings.Contains(mandatory, "- [requirement] title MEM-must — MANDATORY-REQUIREMENT-BODY (MEM-must)") {
		t.Fatalf("mandatory memory rendered wrong: %q %v", mandatory, ids)
	}
	bc := BriefContext{
		Control:            marshal.ControlFree,
		MandatoryMemory:    mandatory,
		MandatoryMemoryIDs: ids,
		MemoryContext:      "OPTIONAL-RECALL-BLOCK " + strings.Repeat("r", 4000) + "\n",
		Memory: []model.MemoryRecordV2{
			budgetMemoryRecord("MEM-confirmed", model.AuthorityPolicy, model.MemoryCategoryDecision, "CONFIRMED-RECALLED-BODY", now),
			budgetMemoryRecord("MEM-optional", model.AuthorityAgent, model.MemoryCategoryNote, "OPTIONAL-RECALLED-BODY", now),
		},
	}
	full := MarshalTaskBrief(task, bc)
	mandatoryAt, recallAt := strings.Index(full, "MANDATORY-REQUIREMENT-BODY"), strings.Index(full, "OPTIONAL-RECALL-BLOCK")
	if mandatoryAt < 0 || recallAt < mandatoryAt || !strings.Contains(full, "CONFIRMED-RECALLED-BODY") {
		t.Fatalf("mandatory memory must render before optional recall:\n%s", full)
	}

	// Step 1 drops only optional recall.
	brief, err := fitWorkerBrief(task, bc, MarshalTaskBrief, len(full)-1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"MANDATORY-REQUIREMENT-BODY", "CONFIRMED-RECALLED-BODY", "Recalled project memory omitted"} {
		if !strings.Contains(brief, want) {
			t.Errorf("trimmed brief lacks %q:\n%s", want, brief)
		}
	}
	for _, gone := range []string{"OPTIONAL-RECALL-BLOCK", "OPTIONAL-RECALLED-BODY"} {
		if strings.Contains(brief, gone) {
			t.Errorf("optional %s survived the trim", gone)
		}
	}

	// Last step: owner-confirmed memory compacts to an ID list, never vanishes.
	bc.MandatoryMemory = strings.TrimSuffix(mandatory, "\n") + " " + strings.Repeat("m", 3000) + "\n"
	withoutOptional := bc
	withoutOptional.MemoryContext = ""
	withoutOptional.Memory = nil
	withoutOptional.MandatoryMemory = compactWorkerMandatoryMemory(append(append([]string(nil), ids...), "MEM-confirmed"))
	tight := len(MarshalTaskBrief(task, withoutOptional)) + 400
	brief, err = fitWorkerBrief(task, bc, MarshalTaskBrief, tight)
	if err != nil {
		t.Fatalf("compaction should fit: %v", err)
	}
	if strings.Contains(brief, "MANDATORY-REQUIREMENT-BODY") || !strings.Contains(brief, "read with memory_recall: MEM-must") || !strings.Contains(brief, "MEM-confirmed") {
		t.Fatalf("compacted brief must name every confirmed ID:\n%s", brief)
	}

	// Required task text alone over the cap still refuses with a typed limit.
	if _, err = fitWorkerBrief(task, bc, MarshalTaskBrief, 64); err == nil {
		t.Fatal("over-cap required text was accepted")
	}
}

func TestWorkerMandatoryMemoryRenderingSelectsAndCaps(t *testing.T) {
	now := time.Now().UTC()
	past := now.Add(-time.Minute)
	records := []model.MemoryRecordV2{
		budgetMemoryRecord("MEM-agent", model.AuthorityAgent, model.MemoryCategoryDecision, "AGENT", now),
		budgetMemoryRecord("MEM-arch", model.AuthorityOperator, model.MemoryCategoryArchitecture, "ARCH", now),
		budgetMemoryRecord("MEM-pref", model.AuthorityOperator, model.MemoryCategoryPreference, "PREF", now.Add(-time.Minute)),
		budgetMemoryRecord("MEM-dec", model.AuthorityOperator, model.MemoryCategoryDecision, "DEC", now),
	}
	expired := budgetMemoryRecord("MEM-expired", model.AuthorityOperator, model.MemoryCategoryDecision, "EXPIRED", now)
	expired.ValidTo = &past
	records = append(records, expired)
	acl := budgetMemoryRecord("MEM-acl", model.AuthorityOperator, model.MemoryCategoryDecision, "ACL", now)
	acl.ACLScope = "peer"
	records = append(records, acl)
	selected := workerMandatoryMemoryRecords(records, now)
	if len(selected) != 2 || selected[0].ID != "MEM-dec" || selected[1].ID != "MEM-pref" {
		t.Fatalf("selected %+v", selected)
	}

	var many []model.MemoryRecordV2
	for i := 0; i < 40; i++ {
		many = append(many, budgetMemoryRecord(fmt.Sprintf("MEM-many-%02d", i), model.AuthorityOperator, model.MemoryCategoryDecision, strings.Repeat("rule ", 400), now.Add(-time.Duration(i)*time.Second)))
	}
	text, ids := renderWorkerMandatoryMemory(workerMandatoryMemoryRecords(many, now), workerMandatoryMemoryBytes)
	if len(text) > workerMandatoryMemoryBytes || len(ids) != 40 || !strings.Contains(text, "more owner-confirmed entries: read them with memory_recall") {
		t.Fatalf("mandatory memory not capped: %d bytes, %d ids", len(text), len(ids))
	}
	var lots []string
	for i := 0; i < 256; i++ {
		lots = append(lots, fmt.Sprintf("MEM-%032d", i))
	}
	if compact := compactWorkerMandatoryMemory(lots); len(compact) > workerMandatoryMemoryCompactBytes+64 || !strings.Contains(compact, "more owner-confirmed entries") || !strings.Contains(compact, lots[0]) {
		t.Fatalf("compacted ID list not bounded: %d bytes", len(compact))
	}
}
