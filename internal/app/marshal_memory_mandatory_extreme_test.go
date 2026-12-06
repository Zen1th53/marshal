//go:build !governed

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// mandatoryWorkerFixture is the accepted-contract fixture (one owner-confirmed
// decision required as policy) plus a MarshalService bound to its runtime with
// real worker recall.
func mandatoryWorkerFixture(t *testing.T) (*Runtime, *MarshalService, projectcontext.Binding, model.MemoryRecordV2, requiredProjectWorkspaceState) {
	t.Helper()
	r, b, record, state := requiredContextFixture(t)
	s := &MarshalService{Store: r.store, ProjectID: r.ProjectID(), runtime: r}
	s.workerRecall = NewMemoryService(r.store).Recall
	return r, s, b, record, state
}

func mandatoryWorkerTask() marshal.Task {
	return marshal.Task{PlanTaskID: "fix", Worker: "worker", Title: "Preserve accepted history", Mode: marshal.Governed}
}

func TestWorkerRecallExcludesBoundMandatoryIDs(t *testing.T) {
	r, s, _, record, _ := mandatoryWorkerFixture(t)
	now := time.Now().UTC()
	other := model.MemoryRecordV2{ID: "MEM-optional-history", ProjectID: r.ProjectID(), Kind: model.MemoryKindSemantic, Lifecycle: model.MemoryDurable, Authority: model.AuthorityVerified,
		Title: "Preserve accepted history notes", Body: "Preserve accepted history OPTIONAL-RECALL-NOTE.", Scope: "project", ScopeID: r.ProjectID(),
		Source: model.MemorySource{Kind: "runtime_service", Reference: "notes"}, ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now}
	other.ContentDigest = other.CanonicalDigest()
	if err := r.store.WriteMemoryV2(t.Context(), other); err != nil {
		t.Fatal(err)
	}

	// Governed mode of a bound plan: the packet carries the mandatory record,
	// so the brief carries none and recall skips it.
	bound := marshal.Run{Process05Bound: true}
	var bc BriefContext
	if err := s.addWorkerMemory(t.Context(), "run", bound, mandatoryWorkerTask(), true, &bc); err != nil {
		t.Fatal(err)
	}
	if bc.MandatoryMemory != "" || len(bc.MandatoryMemoryIDs) != 0 {
		t.Fatalf("governed-mode worker got mandatory memory in its brief: %q", bc.MandatoryMemory)
	}
	report := decodeWorkerBlock(t, bc.MemoryContext)
	for _, item := range report.Records {
		if item.ID == record.ID {
			t.Fatalf("bound mandatory record %s came back through optional recall", record.ID)
		}
	}
	if len(report.Records) != 1 || report.Records[0].ID != other.ID {
		t.Fatalf("optional recall lost unrelated record: %+v", report.Records)
	}

	// Every other route carries the confirmed record in the brief, and recall
	// does not repeat it.
	task := mandatoryWorkerTask()
	task.Mode = marshal.Native
	bc = BriefContext{}
	if err := s.addWorkerMemory(t.Context(), "run", bound, task, true, &bc); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(bc.MandatoryMemory, workerMandatoryMemoryHeader) || !strings.Contains(bc.MandatoryMemory, record.Body) || len(bc.MandatoryMemoryIDs) != 1 || bc.MandatoryMemoryIDs[0] != record.ID {
		t.Fatalf("non-governed worker lacks owner-confirmed memory: %q %v", bc.MandatoryMemory, bc.MandatoryMemoryIDs)
	}
	if strings.Contains(bc.MemoryContext, record.ID) {
		t.Fatal("mandatory record repeated in optional recall")
	}
	brief := MarshalTaskBrief(task, bc)
	if strings.Count(brief, record.Body) != 1 || strings.Index(brief, record.Body) > strings.Index(brief, "OPTIONAL-RECALL-NOTE") {
		t.Fatalf("brief must carry the mandatory body once, before optional recall:\n%s", brief)
	}
}

func TestWorkerInvocationCarriesConfirmedMandatoryMemory(t *testing.T) {
	r, s, b, record, state := mandatoryWorkerFixture(t)
	if !model.MemoryOwnerConfirmed(record) {
		t.Fatal("fixture record must be owner-confirmed")
	}
	var bc BriefContext
	task := mandatoryWorkerTask()
	if err := s.addWorkerMemory(t.Context(), "run", marshal.Run{Process05Bound: true}, task, true, &bc); err != nil {
		t.Fatal(err)
	}
	brief := MarshalTaskBrief(task, bc)
	if strings.Contains(brief, record.Body) {
		t.Fatal("governed-mode brief duplicated the mandatory record the packet carries")
	}
	ctx := context.WithValue(t.Context(), requiredProjectWorkspaceKey{}, requiredProjectWorkspaceProof{Runtime: r, Read: func(context.Context, projectcontext.Binding) (requiredProjectWorkspaceState, error) {
		return state, nil
	}})
	// The packet renders through the same RenderWithPrefix at every stage;
	// "planning" needs no approved plan pin, which the dispatch tests of
	// project_context_execution_extreme_test.go cover separately.
	token, err := r.admitRequiredProjectInvocation(ctx, authz.Principal{ID: b.Principal}, b, projectcontext.Selection{}, brief+"\n", 64<<10, "planning", "")
	if err != nil {
		t.Fatal(err)
	}
	text, receipt, err := r.consumeRequiredProjectInvocation(ctx, token)
	if err != nil || receipt.Outcome != "QUALIFIED" {
		t.Fatalf("invocation not qualified: %+v %v", receipt, err)
	}
	if !strings.Contains(text, brief) || strings.Count(text, record.Body) != 1 {
		t.Fatalf("invocation must carry the worker brief and the confirmed required record whole, once:\n%s", text)
	}
}

// A worker brief keeps an old owner-confirmed decision however many newer
// project rows exist.
func TestWorkerMandatoryMemoryKeepsOldConfirmedUnderNewerRows(t *testing.T) {
	r, _ := memoryOperatorRuntime(t)
	old := writeOldConfirmedUnderNewerRows(t, r.store, r.ProjectID())
	s := &MarshalService{Store: r.store, ProjectID: r.ProjectID(), runtime: r}
	text, ids := s.workerMandatoryMemory(t.Context())
	if !strings.Contains(text, old.ID) || !strings.Contains(strings.Join(ids, ","), old.ID) {
		t.Fatalf("worker brief dropped the old confirmed decision: %q %v", text, ids)
	}
}
