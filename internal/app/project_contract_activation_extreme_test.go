//go:build !governed

package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/store"
)

// Fault injection: the Marshal's allow decision on a draft also re-checks
// the living project before activating it; source added since submission
// refuses the activation.
func TestMarshalAllowRechecksCoverageAtActivation(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	ctx := t.Context()
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	next := accepted.Contract
	next.Revision = accepted.Version + 1
	next.SupersedesDigest = accepted.Digest
	next.RevisionReason = "Reviewed activation"
	audience := store.ProjectContextAudience{Actor: "owner", ScopeIDs: []string{r.ProjectID()}}
	_, inventory, err := r.store.ProjectContractInventory(ctx, next.Project, audience)
	if err != nil {
		t.Fatal(err)
	}
	next.ReviewedInventoryDigest = inventory
	source, _, err := r.store.AdmitMCPProjectContract(ctx, store.MCPProposal{ID: "mcp:activation", Launch: "activation-launch", Owner: "owner", Provider: "codex", Submission: "activation"}, store.ProjectContractSubmission{Action: "project-contract", ExpectedVersion: accepted.Version, Contract: next})
	if err != nil {
		t.Fatal(err)
	}
	digest, _ := next.CanonicalDigest()
	binding, _ := json.Marshal(store.ProjectContractApprovalBinding{ProposalDigest: source.Digest, ContractDigest: digest, InventoryDigest: inventory, ExpectedVersion: accepted.Version})
	req := permission.Request{Kind: "project-contract", Object: next.ID, Scope: r.ProjectID(), Who: "Marshal", Reason: "Review exact contract", ProposalID: source.ID, ApprovalBinding: string(binding), SourceLaunch: source.Launch, SourceOccurrence: "mcp:activation-decision"}
	raw, _ := json.Marshal(map[string]any{"action": "decide", "id": "QUESTION-activation", "allow": true, "reason": "Reviewed exact original contract"})
	if _, _, err = r.store.AdmitMCPProposal(ctx, r.ProjectID(), store.MCPProposal{ID: req.SourceOccurrence, Launch: source.Launch, Owner: "owner", Provider: "codex", Submission: "decision-activation", Payload: string(raw)}); err != nil {
		t.Fatal(err)
	}
	request, _ := json.Marshal(req)
	if err = r.store.AcceptMCPDecision(ctx, r.ProjectID(), req.SourceOccurrence, string(request), req.Key()); err != nil {
		t.Fatal(err)
	}
	if err = r.store.SetMCPProposalState(ctx, r.ProjectID(), req.SourceOccurrence, "applying", "protected test effect"); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, dir, "cmd/late/main.go", "package main\n")
	audit := model.Event{ID: "activation-decided", ProjectID: r.ProjectID(), Type: "PERMISSION_DECIDED", Timestamp: time.Now().UTC(), Data: map[string]any{"kind": req.Kind, "object": req.Object, "scope": req.Scope, "allow": true, "source": "marshal", "source_occurrence": req.SourceOccurrence}}
	handled, err := r.commitBrokerProjectContractPermission(ctx, req, true, audit)
	if !handled || err == nil || !strings.Contains(err.Error(), "changed since this architecture was submitted") || !strings.Contains(err.Error(), "cmd/late") {
		t.Fatalf("an uncovering draft activated: %v %v", handled, err)
	}
	if current, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding()); err != nil || current.Digest != accepted.Digest {
		t.Fatalf("the active contract changed: %v", err)
	}
}
