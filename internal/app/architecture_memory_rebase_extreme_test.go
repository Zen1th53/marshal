//go:build !governed

package app

import (
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

func confirmedTestRecord(t *testing.T, rt *Runtime, id, body string) model.MemoryRecordV2 {
	t.Helper()
	now := time.Now().UTC()
	rec := model.MemoryRecordV2{ID: id, ProjectID: rt.ProjectID(), Revision: 1, Kind: model.MemoryKindDecision, Lifecycle: model.MemoryDurable, Authority: model.AuthorityOperator,
		Confidence: model.ConfidenceVerified, Title: body, Body: body, Scope: "project", ScopeID: rt.ProjectID(),
		ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "runtime_service", Reference: "owner"}}
	rec.ContentDigest = rec.CanonicalDigest()
	if err := rt.Store().WriteMemoryV2(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

// acceptedBeforeMemoryChange admits revision 1 with the given required refs
// against the current memory inventory and records the owner's browser
// Accept of exactly that draft.
func acceptedBeforeMemoryChange(t *testing.T, rt *Runtime, required []projectcontext.MemoryRef) (projectcontext.Contract, string) {
	t.Helper()
	s := rt.Store()
	if err := s.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	project := rt.ProjectContractBinding()
	audience, err := rt.projectContractOwnerAudience(t.Context(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	_, inventory, err := s.ProjectContractInventory(t.Context(), project, audience)
	if err != nil {
		t.Fatal(err)
	}
	c := projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: project, ID: "marshal-project-architecture", Revision: 1, Purpose: "Plan with the owner", Components: []projectcontext.Component{{ID: "core", Responsibility: "Core", Paths: []string{"src"}}}, Invariants: []string{"Owner accepts in the browser"}, Required: required, ReviewedInventoryDigest: inventory}
	sub := store.ProjectContractSubmission{Action: "project-contract", ExpectedVersion: 0, Contract: c}
	if _, _, err = s.AdmitMCPProjectContract(t.Context(), store.MCPProposal{ID: "mcp:first", Launch: "launch-1", Owner: "owner", Provider: "claude", Submission: "first"}, sub); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.RecordProjectContractInstruction(t.Context(), project, "session", "launch-1", "browser:owner-accept", store.BrowserAcceptanceInstruction, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	digest, _ := c.CanonicalDigest()
	return c, digest
}

// The owner confirms a memory record while revision 1 waits, then accepts
// revision 1: the confirmation changes no rule of the revision, so Marshal
// re-bases it onto the current memory and the Accept applies at once. Before
// the fix the Accept stayed unapplied (REQUIRED_CONTEXT_REVIEW_PENDING) and
// the run never reached delivery.
func TestOwnerAcceptAppliesAfterMemoryConfirmedWhileRevisionWaited(t *testing.T) {
	rt := browserContextRuntime(t)
	_, digest := acceptedBeforeMemoryChange(t, rt, []projectcontext.MemoryRef{})
	confirmedTestRecord(t, rt, "MEM-cents", "All money is integer cents.")

	applied, err := rt.ApplyOwnerAcceptedProjectContract(t.Context())
	if err != nil || !applied {
		t.Fatalf("the owner's Accept did not apply after a memory confirmation: applied=%v err=%v", applied, err)
	}
	accepted, err := rt.Store().ReadAcceptedProjectContract(t.Context(), rt.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	if !accepted.Covers(digest) || accepted.Digest == digest {
		t.Fatalf("the active revision is not the re-based form of what the owner accepted: %+v", accepted)
	}
	if len(accepted.Contract.Required) != 1 || accepted.Contract.Required[0].ID != "MEM-cents" || accepted.Contract.Required[0].Class != projectcontext.ContextOnly {
		t.Fatalf("the confirmed record is not carried as project context: %+v", accepted.Contract.Required)
	}
	status := ArchitectureStatus{Exists: true, Revision: 1, Accepted: true}
	state := []byte(`{"architecture":{"source_contract":{"id":"marshal-project-architecture","revision":1,"digest":"` + digest + `"}}}`)
	if err := rt.bindArchitectureAcceptance(t.Context(), state, &status); err != nil || !status.Accepted || status.OwnerAccepted {
		t.Fatalf("the Board does not read the re-based revision as the one the owner accepted: %+v %v", status, err)
	}
}

// A retired record that the revision required as a binding rule changes the
// revision: the Accept does not apply, and the re-based revision is offered
// for the owner's review at once, without waiting for the planner.
func TestOwnerAcceptOffersFreshRevisionWhenMemoryChangeAltersRules(t *testing.T) {
	rt := browserContextRuntime(t)
	rec := confirmedTestRecord(t, rt, "MEM-rule", "Every public function has a docstring.")
	ref := projectcontext.MemoryRef{Scope: rec.Scope, ScopeID: rec.ScopeID, ID: rec.ID, ProjectID: rec.ProjectID, Revision: rec.Revision, ContentDigest: rec.ContentDigest,
		StateFingerprint: projectcontext.MemoryFingerprint(rec), Class: projectcontext.ContextOnly, Applies: projectcontext.Applicability{ProjectWide: true}, AcceptanceOccurrence: "test", Reason: "owner rule"}
	ref.Class = projectcontext.Constraint
	_, digest := acceptedBeforeMemoryChange(t, rt, []projectcontext.MemoryRef{ref})
	if _, err := rt.Store().UpdateMemory(t.Context(), rt.ProjectID(), rec.ID, rec.Revision, func(r *model.MemoryRecordV2) error {
		r.Lifecycle = model.MemorySuperseded
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	applied, err := rt.ApplyOwnerAcceptedProjectContract(t.Context())
	if applied || !errors.Is(err, store.ErrArchitectureMemoryChanged) {
		t.Fatalf("an Accept whose rules changed must not apply silently: applied=%v err=%v", applied, err)
	}
	if _, err := rt.Store().ReadAcceptedProjectContract(t.Context(), rt.ProjectContractBinding()); !errors.Is(err, projectcontext.ErrReviewPending) {
		t.Fatalf("something was activated: %v", err)
	}
	pending, found, err := rt.Store().ReadPendingProjectContract(t.Context(), rt.ProjectContractBinding(), "")
	if err != nil || !found || pending.Digest == digest || pending.Revision != 1 {
		t.Fatalf("no fresh revision offered for review: %+v %v %v", pending, found, err)
	}
}

func writeUnconfirmed(t *testing.T, rt *Runtime, id, body string) {
	t.Helper()
	now := time.Now().UTC()
	rec := model.MemoryRecordV2{ID: id, ProjectID: rt.ProjectID(), Revision: 1, Kind: model.MemoryKindDecision, Lifecycle: model.MemoryCandidate, Authority: model.AuthorityAgent,
		Confidence: model.ConfidenceInferred, Title: body, Body: body, Scope: "project", ScopeID: rt.ProjectID(),
		ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "agent", Reference: "planner"}}
	rec.ContentDigest = rec.CanonicalDigest()
	if err := rt.Store().WriteMemoryV2(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
}

func contractWithInvariants(rt *Runtime, invariants ...string) projectcontext.Contract {
	return projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: rt.ProjectContractBinding(), ID: "marshal-project-architecture", Revision: 1, Purpose: "Shop", Invariants: invariants}
}
