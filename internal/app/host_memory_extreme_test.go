//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

func TestMCPServiceMemoryRetryPreservesCandidateAndLaunch(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("queue unavailable")
	var requests []permission.Request
	service := r.MCPService(func(req permission.Request) error { requests = append(requests, req); return failed })
	launch := MCPLaunch{ID: "launch-one", Owner: "chat-one", Provider: "codex", Session: "session-one"}
	raw := json.RawMessage(`{"submission_id":"memory-one","title":"Storage convention","body":"Use the canonical project store."}`)
	if _, err := service.SubmitMemory(t.Context(), launch, raw); !errors.Is(err, failed) {
		t.Fatalf("queue failure lost: %v", err)
	}
	failed = nil
	out, err := service.SubmitMemory(t.Context(), launch, raw)
	if err != nil {
		t.Fatal(err)
	}
	var receipt MCPMemoryReceipt
	if err = json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 || requests[0].Object != requests[1].Object || receipt.MemoryID != requests[0].Object || receipt.Persisted {
		t.Fatalf("retry changed admission: %+v %+v", requests, receipt)
	}
	candidate, err := r.store.MCPMemory(t.Context(), r.ProjectID(), receipt.OccurrenceID)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Record.SessionID != launch.Session || candidate.Record.Source.Reference != launch.Owner || candidate.Record.ExtMeta["launch_id"] != launch.ID {
		t.Fatalf("launch provenance lost: %+v", candidate.Record)
	}
	if _, err = service.SubmitMemory(t.Context(), launch, json.RawMessage(`{"submission_id":"memory-one","title":"Other","body":"Changed payload"}`)); err == nil {
		t.Fatal("changed payload reused admission")
	}
	if _, err = service.ReadMemoryReceipt(context.Background(), launch, json.RawMessage(`{"submission_id":"memory-one"}`)); err != nil {
		t.Fatal(err)
	}
}

func TestMCPServiceContractInspectionRequiresProvisionedAuthority(t *testing.T) {
	r := architectureServerRuntime(t)
	service := r.MCPService(nil)
	_, err := service.ProjectContract(t.Context(), MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex"}, "project_contract_inventory", json.RawMessage(`{}`))
	if !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("inspection without composition authority: %v", err)
	}
}

func TestMCPServicePermissionAdmissionBindsJournalAndSkipsSettledOccurrence(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	var pending permission.Request
	service := r.MCPService(func(req permission.Request) error { pending = req; return nil })
	launch := MCPLaunch{ID: "launch-one", Owner: "chat-one", Provider: "codex", Session: "session-one"}
	if _, err := service.SubmitMemory(t.Context(), launch, json.RawMessage(`{"submission_id":"admission-one","title":"Storage convention","body":"Keep the canonical journal."}`)); err != nil {
		t.Fatal(err)
	}
	pending.SourceLaunch = "untrusted-claim"
	bound, settled, err := r.AdmitPermissionRequest(t.Context(), pending)
	if err != nil || settled || bound.SourceLaunch != launch.ID || bound.SourceOccurrence != bound.ProposalID {
		t.Fatalf("source not bound to journal: %+v %v %v", bound, settled, err)
	}
	if err = r.store.SetMCPProposalState(t.Context(), r.ProjectID(), bound.SourceOccurrence, "applied", "completed"); err != nil {
		t.Fatal(err)
	}
	_, settled, err = r.AdmitPermissionRequest(t.Context(), pending)
	if err != nil || !settled {
		t.Fatalf("settled occurrence queued again: %v %v", settled, err)
	}
}
