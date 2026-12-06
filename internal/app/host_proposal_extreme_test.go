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

// An accepted (committed) proposal is never recorded as rejected when its
// journal outcome is reconciled into the receipt and its audit.
func TestReconciledCommittedProposalIsNotRecordedRejected(t *testing.T) {
	r := architectureServerRuntime(t)
	ctx := t.Context()
	if err := r.store.InitMCPProposals(ctx); err != nil {
		t.Fatal(err)
	}
	p, _, err := r.store.AdmitMCPProposal(ctx, r.ProjectID(), store.MCPProposal{ID: "mcp:kept", Launch: "launch-one", Owner: "owner-one", Provider: "codex", Submission: "kept", Payload: `{}`})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.store.SetMCPProposalState(ctx, r.ProjectID(), p.ID, "committed", "canonical memory decision committed"); err != nil {
		t.Fatal(err)
	}
	if err = r.store.ResolveMarshalProposal(ctx, r.ProjectID(), p.ID, "committed"); err != nil {
		t.Fatal(err)
	}
	if outcome, err := r.store.MCPProposalLegacyOutcome(ctx, r.ProjectID(), p.ID); err != nil || outcome != "committed" {
		t.Fatalf("journal outcome = %q, %v", outcome, err)
	}
	if err = r.MCPService(nil).ReconcileProposalOutcome(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	saved, err := r.store.MCPProposal(ctx, r.ProjectID(), p.ID)
	if err != nil || saved.State != "committed" {
		t.Fatalf("accepted proposal receipt = %+v, %v", saved, err)
	}
	for outcome, want := range map[string]string{"applied": "applied", "answered": "applied", "committed": "committed", "denied": "denied", "superseded": "rejected", "failed": "rejected"} {
		if got := ProposalReceiptState(outcome); got != want {
			t.Errorf("ProposalReceiptState(%q) = %q, want %q", outcome, got, want)
		}
	}
}

func TestMCPDecisionJournalKeepsReviewedBindingAcrossServiceReplacement(t *testing.T) {
	r := architectureServerRuntime(t)
	ctx := t.Context()
	if err := r.store.InitMCPProposals(ctx); err != nil {
		t.Fatal(err)
	}
	launch := MCPLaunch{ID: "launch", Owner: "owner", Provider: "provider"}
	service := r.MCPService(nil)
	payload := json.RawMessage(`{"action":"decide","id":"question","allow":true,"reason":"reviewed"}`)
	p, fresh, err := service.AdmitProposal(ctx, launch, "answer", payload)
	if err != nil || !fresh {
		t.Fatalf("admission: fresh=%v err=%v", fresh, err)
	}
	req := permission.Request{Kind: "marshal-command", Object: "/marshal deliver", RunID: "run", ApprovalBinding: "exact-reviewed-binding"}
	foreign := launch
	foreign.Owner = "other-owner"
	if err := service.AcceptProposalDecision(ctx, foreign, p.ID, req); err == nil {
		t.Fatal("foreign owner accepted a decision")
	}
	if err := service.AcceptProposalDecision(ctx, launch, p.ID, req); err != nil {
		t.Fatal(err)
	}
	replayed, fresh, err := r.MCPService(nil).AdmitProposal(ctx, launch, "answer", payload)
	if err != nil || fresh || replayed.ID != p.ID || replayed.State != "answer_accepted" {
		t.Fatalf("replaced service changed receipt: %+v fresh=%v err=%v", replayed, fresh, err)
	}
	pending, err := r.store.PendingMarshalProposals(ctx, r.ProjectID())
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending journal: %+v %v", pending, err)
	}
	receiptJSON, err := r.MCPService(nil).ReadProposalReceipt(ctx, launch, json.RawMessage(`{"submission_id":"answer"}`))
	if err != nil {
		t.Fatal(err)
	}
	var receipt MCPProposalReceipt
	if err := json.Unmarshal(receiptJSON, &receipt); err != nil || receipt.OccurrenceID != p.ID || receipt.State != "answer_accepted" {
		t.Fatalf("receipt: %+v %v", receipt, err)
	}
	var bound permission.Request
	if err := json.Unmarshal([]byte(pending[0].RequestJSON), &bound); err != nil {
		t.Fatal(err)
	}
	req.SourceLaunch, req.SourceOccurrence = launch.ID, p.ID
	if bound != req {
		t.Fatalf("reviewed binding changed: %+v", bound)
	}
	changed := json.RawMessage(`{"action":"decide","id":"question","allow":false,"reason":"changed"}`)
	if _, _, err := service.AdmitProposal(ctx, launch, "answer", changed); err == nil {
		t.Fatal("submission accepted a changed payload")
	}
}

func TestMCPProposalSubmitReplaysWithoutTerminal(t *testing.T) {
	r := architectureServerRuntime(t)
	ctx := t.Context()
	if err := r.store.InitMCPProposals(ctx); err != nil {
		t.Fatal(err)
	}
	launch := MCPLaunch{ID: "launch", Owner: "owner", Provider: "provider"}
	service := r.MCPService(nil)
	raw := json.RawMessage(`{"submission_id":"setting","proposal":{"action":"setting","key":"acceptance-mode","value":"marshal"}}`)
	applications := 0
	prepare := func(input MCPProposalInput) (func(string) error, error) {
		if input.Action != "setting" || input.Decision != nil {
			t.Fatalf("unexpected input: %+v", input)
		}
		return func(id string) error {
			applications++
			return service.RecordProposalState(ctx, id, "applying", "canonical application admitted")
		}, nil
	}
	out, err := service.SubmitProposal(ctx, launch, raw, prepare)
	if err != nil {
		t.Fatal(err)
	}
	var receipt MCPProposalReceipt
	if err := json.Unmarshal(out, &receipt); err != nil || receipt.State != "applying" {
		t.Fatalf("receipt: %+v %v", receipt, err)
	}
	replayed, err := r.MCPService(nil).SubmitProposal(ctx, launch, raw, func(MCPProposalInput) (func(string) error, error) {
		t.Fatal("settled replay reached the application adapter")
		return nil, nil
	})
	if err != nil || string(out) != string(replayed) || applications != 1 {
		t.Fatalf("replay changed receipt or application: %s %v count=%d", replayed, err, applications)
	}
	changed := json.RawMessage(`{"submission_id":"setting","proposal":{"action":"setting","key":"acceptance-mode","value":"user"}}`)
	_, err = service.SubmitProposal(ctx, launch, changed, prepare)
	if refusal, ok := marshal.RefusalOf(err); !ok || refusal.Code != marshal.RefusalCodeStaleBinding {
		t.Fatalf("changed submission: %v", err)
	}
	invalid := json.RawMessage(`{"submission_id":"bad","proposal":{"action":"decide","id":"question","allow":null,"reason":"reviewed"}}`)
	_, err = service.SubmitProposal(ctx, launch, invalid, prepare)
	if refusal, ok := marshal.RefusalOf(err); !ok || refusal.Code != marshal.RefusalCodeParseInvalid {
		t.Fatalf("invalid answer: %v", err)
	}
}
