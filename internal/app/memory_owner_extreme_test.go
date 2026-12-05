//go:build !governed

package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestCommandEditMemoryReportsRebindForRequiredRecord(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	_, required := requiredAcceptedContextFixture(t, r)
	page, err := r.OwnerMemoryList(ctx, MemoryOwnerQuery{View: MemoryOwnerViewConfirmed})
	if err != nil || len(page.Entries) != 1 || !page.Entries[0].Mandatory || page.Entries[0].MandatoryClass != projectcontext.Policy {
		t.Fatalf("required record not marked mandatory: %+v %v", page.Entries, err)
	}
	current, err := r.store.GetMemoryV2(t.Context(), r.ProjectID(), required.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Relabelling a required record changes its revision: it must be bound again.
	relabelled, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, current, "relabel-required"), MemoryConfirmRequest{MemoryID: current.ID, ExpectedRevision: current.Revision, ExpectedDigest: current.ContentDigest, Category: model.MemoryCategoryRequirement})
	if err != nil || relabelled.AlreadyDone || !relabelled.RebindRequired || !relabelled.ContractStale || relabelled.Notice != fmt.Sprintf(MemoryNoticeRebindFormat, required.ID, required.ID) || relabelled.Category != model.MemoryCategoryRequirement {
		t.Fatalf("category change of a required record: %+v %v", relabelled, err)
	}
	if current, err = r.store.GetMemoryV2(t.Context(), r.ProjectID(), required.ID); err != nil {
		t.Fatal(err)
	}
	res, err := r.CommandEditMemory(ctx, ownerEnvelope(r, current, "edit-required"), MemoryEditRequest{MemoryID: current.ID, ExpectedRevision: current.Revision, ExpectedDigest: current.ContentDigest, Title: current.Title, Body: "Preserve original accepted history, evidence and receipts."})
	if err != nil {
		t.Fatal(err)
	}
	if !res.RebindRequired || !res.ContractStale || res.Notice != fmt.Sprintf(MemoryNoticeRebindFormat, required.ID, res.ID) {
		t.Fatalf("edit of a required record: %+v", res)
	}
	// Confirming any other memory changes the inventory of the accepted
	// contract: it is stale, though nothing needs rebinding.
	other := ownerTestMemory(t, r, "MEM-after-contract", nil)
	confirmed, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, other, "confirm-after-contract"), MemoryConfirmRequest{MemoryID: other.ID, ExpectedRevision: other.Revision, ExpectedDigest: other.ContentDigest, Category: model.MemoryCategoryDecision})
	if err != nil || !confirmed.ContractStale || confirmed.RebindRequired || confirmed.Notice != MemoryNoticeContractStale {
		t.Fatalf("confirm after an accepted contract: %+v %v", confirmed, err)
	}
}

func submitMemoryService(t *testing.T) (*Runtime, *MCPService) {
	t.Helper()
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	return r, r.MCPService(func(permission.Request) error { return nil })
}

func TestSubmitMemoryCategoryAndSixteenKiBBody(t *testing.T) {
	r, service := submitMemoryService(t)
	launch := MCPLaunch{ID: "launch-kind", Owner: "chat", Provider: "codex", Session: "session-kind"}
	body := strings.Repeat("Keep the canonical store. ", model.MemoryBodyMaxBytes/25+1)[:model.MemoryBodyMaxBytes-1] + "."
	args, _ := json.Marshal(map[string]any{"submission_id": "memory-kind", "title": "Store decision", "body": body, "kind": "decision"})
	out, err := service.SubmitMemory(t.Context(), launch, args)
	if err != nil {
		t.Fatal(err)
	}
	var receipt MCPMemoryReceipt
	if err = json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	candidate, err := r.store.MCPMemory(t.Context(), r.ProjectID(), receipt.OccurrenceID)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Record.Kind != model.MemoryKindDecision || candidate.Record.ExtMeta["category"] != "decision" || len(candidate.Record.Body) != model.MemoryBodyMaxBytes || model.MemoryCategoryOf(candidate.Record) != model.MemoryCategoryDecision {
		t.Fatalf("categorised candidate %+v", candidate.Record.ExtMeta)
	}
	note, _ := json.Marshal(map[string]any{"submission_id": "memory-note", "title": "Release note", "body": "Shipped the owner confirm.", "kind": "done"})
	out, err = service.SubmitMemory(t.Context(), launch, note)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	if done, err := r.store.MCPMemory(t.Context(), r.ProjectID(), receipt.OccurrenceID); err != nil || done.Record.Kind != model.MemoryKindSemantic || done.Record.ExtMeta["category"] != "done" {
		t.Fatalf("done candidate %+v %v", done.Record, err)
	}
	over, _ := json.Marshal(map[string]any{"submission_id": "memory-over", "title": "Too long", "body": body + "x"})
	if _, err := service.SubmitMemory(t.Context(), launch, over); err == nil || !strings.Contains(err.Error(), "16384") {
		t.Fatalf("over-cap body: %v", err)
	}
	bad, _ := json.Marshal(map[string]any{"submission_id": "memory-bad", "title": "Bad kind", "body": "x", "kind": "Decision"})
	if _, err := service.SubmitMemory(t.Context(), launch, bad); err == nil || !strings.Contains(err.Error(), "decision, requirement, preference, architecture, done or note") {
		t.Fatalf("invalid kind: %v", err)
	}
}

func TestSubmitMemoryDigestUnchangedWithoutCategory(t *testing.T) {
	r, service := submitMemoryService(t)
	launch := MCPLaunch{ID: "launch-digest", Owner: "chat", Provider: "codex", Session: "session-digest"}
	sources := []MCPMemorySource{{Path: "docs/store.md"}}
	// The digest a submission had before categories existed.
	legacy, _ := json.Marshal(struct {
		Title, Body string
		Sources     []MCPMemorySource
	}{"Storage convention", "Use the canonical project store.", sources})
	sum := sha256.Sum256(legacy)
	want := hex.EncodeToString(sum[:])
	raw := json.RawMessage(`{"submission_id":"memory-digest","title":"Storage convention","body":"Use the canonical project store.","sources":[{"path":"docs/store.md"}]}`)
	out, err := service.SubmitMemory(t.Context(), launch, raw)
	if err != nil {
		t.Fatal(err)
	}
	var receipt MCPMemoryReceipt
	if err = json.Unmarshal(out, &receipt); err != nil || receipt.PayloadDigest != want {
		t.Fatalf("uncategorised digest %s, want %s (%v)", receipt.PayloadDigest, want, err)
	}
	candidate, err := r.store.MCPMemory(t.Context(), r.ProjectID(), receipt.OccurrenceID)
	if err != nil || candidate.Record.Kind != model.MemoryKindSemantic || candidate.Record.ExtMeta["category"] != nil {
		t.Fatalf("uncategorised candidate %+v %v", candidate.Record, err)
	}
	withKind := json.RawMessage(`{"submission_id":"memory-digest-kind","title":"Storage convention","body":"Use the canonical project store.","sources":[{"path":"docs/store.md"}],"kind":"requirement"}`)
	out, err = service.SubmitMemory(t.Context(), launch, withKind)
	if err != nil {
		t.Fatal(err)
	}
	var categorised MCPMemoryReceipt
	if err = json.Unmarshal(out, &categorised); err != nil || categorised.PayloadDigest == want {
		t.Fatalf("a category must change the payload digest: %+v %v", categorised, err)
	}
}

func TestContractInventoryPageOf32(t *testing.T) {
	r := architectureServerRuntime(t)
	control, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i := 0; i < projectcontext.InventoryPageMaximum; i++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("inventory-%d", i)))
		rec := model.MemoryRecordV2{ID: "MEM-" + hex.EncodeToString(sum[:16]), ProjectID: r.ProjectID(), Kind: model.MemoryKindDecision, Lifecycle: model.MemoryDurable, Confidence: model.ConfidenceInferred, Authority: model.AuthorityOperator, Title: "Decision", Body: "An owner-confirmed decision.", Scope: "project", ScopeID: r.ProjectID(), ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "live_mcp", Reference: "chat"}}
		if err := r.store.WriteMemoryV2(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	service := r.MCPService(nil)
	service.LocalControl = control
	launch := MCPLaunch{ID: "launch", Owner: "owner", Provider: "codex"}
	for _, args := range []string{`{}`, `{"limit":32}`, `{"limit":100}`} {
		out, err := service.ProjectContract(t.Context(), launch, "project_contract_inventory", json.RawMessage(args))
		if err != nil {
			t.Fatalf("%s: %v", args, err)
		}
		var page store.ProjectContractInventoryPage
		if err = json.Unmarshal(out, &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Entries) != projectcontext.InventoryPageMaximum || page.NextAfterID != "" || len(out) > projectcontext.InventoryPageBytes {
			t.Fatalf("%s: one page of %d entries (%d bytes, next %q)", args, len(page.Entries), len(out), page.NextAfterID)
		}
	}
}

// A record the accepted contract requires keeps its rebind notice even when
// it is agent memory (an additional fact needs no owner authority): confirm
// and tombstone both report it.
func TestOwnerMemoryRebindNoticeForRequiredAgentRecord(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	_, required := requiredAcceptedContextFixture(t, r)
	demote := func() model.MemoryRecordV2 {
		t.Helper()
		current, err := r.store.GetMemoryV2(t.Context(), r.ProjectID(), required.ID)
		if err != nil {
			t.Fatal(err)
		}
		updated, err := r.store.UpdateMemory(t.Context(), r.ProjectID(), required.ID, current.Revision, func(m *model.MemoryRecordV2) error {
			m.Authority = model.AuthorityAgent
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return updated
	}
	agent := demote()
	confirmed, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, agent, "confirm-required-agent"), MemoryConfirmRequest{MemoryID: agent.ID, ExpectedRevision: agent.Revision, ExpectedDigest: agent.ContentDigest, Category: model.MemoryCategoryDecision})
	if err != nil || !confirmed.RebindRequired || !strings.Contains(confirmed.Notice, fmt.Sprintf(MemoryNoticeRebindFormat, agent.ID, agent.ID)) {
		t.Fatalf("confirm of a required agent record: %+v %v", confirmed, err)
	}
	agent = demote()
	tombstoned, err := r.CommandTombstoneMemory(ctx, ownerEnvelope(r, agent, "tombstone-required-agent"), MemoryDecisionRequest{MemoryID: agent.ID, ExpectedRevision: agent.Revision, ExpectedDigest: agent.ContentDigest, Reason: "retired"})
	if err != nil || !tombstoned.RebindRequired || !tombstoned.ContractStale || !strings.Contains(tombstoned.Notice, "was required by the accepted project contract") {
		t.Fatalf("tombstone of a required agent record: %+v %v", tombstoned, err)
	}
}

// A bound worker's recall leaves out only the required records the packet
// delivers to its task: a task-only ref of another task stays recallable.
func TestBoundMandatoryMemoryIDsFollowApplicability(t *testing.T) {
	r, _ := memoryOperatorRuntime(t)
	_, required := requiredAcceptedContextFixture(t, r, true)
	s := &MarshalService{runtime: r}
	if ids := s.boundMandatoryMemoryIDs(t.Context(), "fix"); !ids[required.ID] {
		t.Fatalf("the task the ref applies to still recalls it: %v", ids)
	}
	if ids := s.boundMandatoryMemoryIDs(t.Context(), "other-task"); ids[required.ID] {
		t.Fatalf("another task loses a record its packet does not carry: %v", ids)
	}
}
