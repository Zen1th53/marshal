package app

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestDeferredMemoryBuildsProjectionsOnFirstRecall(t *testing.T) {
	root := runtimeRepo(t).Path()
	if _, err := BootstrapWithOptions(t.Context(), root, BootstrapOptions{DeferKnowledgeIndex: true}); err != nil {
		t.Fatal(err)
	}
	owner, err := OpenWithOptions(t.Context(), root, Options{DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	projectID, now := owner.ProjectID(), time.Now().UTC()
	record := model.MemoryRecordV2{
		ID: "MEM-deferred", ProjectID: projectID, Kind: model.MemoryKindSemantic,
		Lifecycle: model.MemoryDurable, Authority: model.AuthorityVerified,
		Title: "Quartz baselines", Body: "Quartz remains the baseline across releases.",
		Scope: string(model.ScopeProject), ScopeID: projectID,
		Source:     model.MemorySource{Kind: "runtime_service", Reference: "fixture"},
		ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now,
	}
	if err := owner.Store().WriteMemoryV2(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	client, err := OpenWithOptions(t.Context(), root, Options{ClientOnly: true, DeferKnowledgeIndex: true, DeferMemoryProjections: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	memory := client.Memory()
	if results, err := memory.lexicalIndex.Search(t.Context(), projectID, "quartz", 5); err != nil || len(results) != 0 {
		t.Fatalf("open eagerly indexed canonical memory: %v, %v", results, err)
	}
	principal := authz.Principal{ID: "reader", Role: authz.Role{Name: "operator", Authorities: []authz.Authority{authz.AuthorityPolicyAdmin}}}
	result, err := memory.Recall(t.Context(), principal, RecallRequest{ProjectID: projectID, Query: "quartz"})
	if err != nil || len(result.Results) != 1 || result.Results[0].ID != record.ID {
		t.Fatalf("first recall did not load canonical memory: %+v, %v", result.Results, err)
	}
	if results, err := memory.lexicalIndex.Search(t.Context(), projectID, "quartz", 5); err != nil || len(results) != 1 {
		t.Fatalf("first recall did not build the lexical projection: %v, %v", results, err)
	}
}
