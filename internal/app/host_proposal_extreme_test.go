//go:build !governed

package app

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestMCPProposalApplicationJournalSurvivesServiceReplacement(t *testing.T) {
	r := architectureServerRuntime(t)
	ctx := t.Context()
	if err := r.store.InitMCPProposals(ctx); err != nil {
		t.Fatal(err)
	}
	launch := MCPLaunch{ID: "launch-one", Owner: "owner-one", Provider: "codex"}
	p, _, err := r.store.AdmitMCPProposal(ctx, r.ProjectID(), store.MCPProposal{ID: "mcp:application", Launch: launch.ID, Owner: launch.Owner, Provider: launch.Provider, Submission: "application", Payload: `{"action":"setting","key":"acceptance-mode","value":"marshal"}`})
	if err != nil {
		t.Fatal(err)
	}
	req := permission.Request{Kind: "marshal-command", ProposalID: p.ID, SourceLaunch: launch.ID, SourceOccurrence: p.ID}
	service := r.MCPService(nil)
	if _, err = service.BeginProposalApplication(ctx, MCPLaunch{ID: "other-launch"}, req); err == nil {
		t.Fatal("foreign launch admitted")
	}
	p, err = service.BeginProposalApplication(ctx, launch, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.MCPService(nil).BeginProposalApplication(ctx, launch, req); !errors.Is(err, ErrMCPProposalSettled) {
		t.Fatalf("duplicate application admitted: %v", err)
	}
	refusal := marshal.NewRefusalError(marshal.RefusalReceipt{Code: marshal.RefusalCodeStaleBinding, Message: "reviewed state changed", Effects: marshal.EffectsNone, NextCommands: []string{"/marshal status"}}, errors.New("changed"))
	if err = service.FinishProposalApplication(ctx, req, p, true, refusal, "canonical application completed"); err != nil {
		t.Fatal(err)
	}
	saved, err := r.store.MCPProposal(ctx, r.ProjectID(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.MCPService(nil).ProposalReceipt(ctx, saved)
	if err != nil {
		t.Fatal(err)
	}
	var receipt MCPProposalReceipt
	if err = json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.State != "rejected" || receipt.Code != marshal.RefusalCodeStaleBinding || receipt.Effects != marshal.EffectsNone || len(receipt.NextCommands) != 1 {
		t.Fatalf("lost durable refusal: %+v", receipt)
	}
	if _, err = service.BeginProposalApplication(ctx, launch, req); !errors.Is(err, ErrMCPProposalSettled) {
		t.Fatalf("settled refusal reapplied: %v", err)
	}
}

func TestMCPProposalApplicationKeepsTypedCommitReceipt(t *testing.T) {
	r := architectureServerRuntime(t)
	ctx := t.Context()
	if err := r.store.InitMCPProposals(ctx); err != nil {
		t.Fatal(err)
	}
	launch := MCPLaunch{ID: "launch-one", Owner: "owner-one", Provider: "codex"}
	p, _, err := r.store.AdmitMCPProposal(ctx, r.ProjectID(), store.MCPProposal{ID: "mcp:typed", Launch: launch.ID, Owner: launch.Owner, Provider: launch.Provider, Submission: "typed", Payload: `{}`})
	if err != nil {
		t.Fatal(err)
	}
	req := permission.Request{Kind: "memory", ProposalID: p.ID, SourceLaunch: launch.ID, SourceOccurrence: p.ID}
	service := r.MCPService(nil)
	if _, err = service.BeginProposalApplication(ctx, launch, req); err != nil {
		t.Fatal(err)
	}
	if err = r.store.SetMCPProposalState(ctx, r.ProjectID(), p.ID, "committed", "index_pending"); err != nil {
		t.Fatal(err)
	}
	if err = service.FinishProposalApplication(ctx, req, p, true, errors.New("projection unavailable"), "canonical application completed"); err != nil {
		t.Fatal(err)
	}
	saved, err := r.store.MCPProposal(ctx, r.ProjectID(), p.ID)
	if err != nil || saved.State != "committed" || saved.Reason != "index_pending" {
		t.Fatalf("typed commit replaced: %+v %v", saved, err)
	}
}
