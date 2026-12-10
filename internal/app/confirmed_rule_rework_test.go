//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

const (
	ruleLaunch    = "launch-1"
	ruleOwn       = "Owner accepts in the browser"
	ruleDocstring = "Every public function has a docstring"
	ruleMoney     = "All money is integer cents"
)

// ruleReview is a project whose architecture revision waits for the owner's
// Accept while the owner works on the memory records its rules restate.
type ruleReview struct {
	rt      *Runtime
	ctx     context.Context
	s       *store.Store
	project projectcontext.ProjectBinding
	accepts int
}

func newRuleReview(t *testing.T) *ruleReview {
	t.Helper()
	rt, ctx := memoryOperatorRuntime(t)
	if err := rt.Store().InitMCPProposals(ctx); err != nil {
		t.Fatal(err)
	}
	return &ruleReview{rt: rt, ctx: ctx, s: rt.Store(), project: rt.ProjectContractBinding()}
}

// docstringRecord is the agent-saved record ruleDocstring restates.
func (f *ruleReview) docstringRecord(t *testing.T) model.MemoryRecordV2 {
	t.Helper()
	return ownerTestMemory(t, f.rt, "MEM-agent-doc", func(m *model.MemoryRecordV2) {
		m.Title = "Docstring convention"
		m.Body = "Function names are snake_case and every public function has a docstring."
	})
}

// inventoryDigest is the digest of the confirmed memory the planner reads now.
func (f *ruleReview) inventoryDigest(t *testing.T) string {
	t.Helper()
	audience, err := f.rt.projectContractOwnerAudience(f.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	_, inventory, err := f.s.ProjectContractInventory(f.ctx, f.project, audience)
	if err != nil {
		t.Fatal(err)
	}
	return inventory
}

// draft submits revision 1 as the planner would, with no required memory,
// reviewed against the memory inventory with the given digest, and returns it
// as the revision that waits for Accept.
func (f *ruleReview) draft(t *testing.T, id, purpose, inventory string, invariants ...string) store.PendingProjectContract {
	t.Helper()
	c := projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: f.project, ID: "marshal-project-architecture", Revision: 1, Purpose: purpose,
		Components: []projectcontext.Component{{ID: "core", Responsibility: "Core", Paths: []string{"src"}}},
		Invariants: invariants, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory}
	sub := store.ProjectContractSubmission{Action: "project-contract", ExpectedVersion: 0, Contract: c}
	if _, _, err := f.s.AdmitMCPProjectContract(f.ctx, store.MCPProposal{ID: "mcp:" + id, Launch: ruleLaunch, Owner: "owner", Provider: "claude", Submission: id}, sub); err != nil {
		t.Fatal(err)
	}
	pending := f.waiting(t)
	if pending.Occurrence != "mcp:"+id {
		t.Fatalf("the planner's draft %s does not wait for Accept: %s waits", id, pending.Occurrence)
	}
	return pending
}

// waiting is the revision that waits for the owner's Accept now.
func (f *ruleReview) waiting(t *testing.T) store.PendingProjectContract {
	t.Helper()
	pending, found, err := f.s.ReadPendingProjectContract(f.ctx, f.project, ruleLaunch)
	if err != nil || !found {
		t.Fatalf("no revision waits for Accept: found=%v err=%v", found, err)
	}
	return pending
}

// refresh lets the waiting revision pick up the owner's memory changes, as
// opening its review does, and reports whether that replaced it.
func (f *ruleReview) refresh(t *testing.T) bool {
	t.Helper()
	_, refreshed, err := f.s.RefreshPendingProjectContract(f.ctx, f.project, ruleLaunch, f.rt.projectContractOwnerAudience, time.Now().UTC())
	if err != nil {
		t.Fatalf("the waiting revision could not be refreshed: %v", err)
	}
	return refreshed
}

// confirm is the owner's confirmation of rec; it returns the confirmed record.
func (f *ruleReview) confirm(t *testing.T, rec model.MemoryRecordV2) model.MemoryRecordV2 {
	t.Helper()
	res, err := f.rt.CommandConfirmMemory(f.ctx, ownerEnvelope(f.rt, rec, "confirm-"+rec.ID), MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest, Category: model.MemoryCategoryDecision})
	if err != nil || res.Authority != string(model.AuthorityOperator) {
		t.Fatalf("the owner's confirmation of %s: %+v %v", rec.ID, res, err)
	}
	stored, err := f.s.GetMemoryV2(f.ctx, f.rt.ProjectID(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

// accept records the owner's browser Accept of exactly the revision pending.
func (f *ruleReview) accept(t *testing.T, pending store.PendingProjectContract) {
	t.Helper()
	f.accepts++
	if _, err := f.s.RecordProjectContractBrowserAcceptance(f.ctx, f.project, "session", pending.Launch, fmt.Sprintf("browser:rule-accept-%d", f.accepts), pending.Digest, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatalf("the owner's Accept of %s was not recorded: %v", pending.Digest, err)
	}
}

// acceptAndApply is the owner's Accept of pending, applied at once; it returns
// the accepted contract, which must be exactly that revision.
func (f *ruleReview) acceptAndApply(t *testing.T, pending store.PendingProjectContract) store.AcceptedProjectContract {
	t.Helper()
	f.accept(t, pending)
	applied, err := f.rt.ApplyOwnerAcceptedProjectContract(f.ctx)
	if err != nil || !applied {
		t.Fatalf("the owner's Accept did not apply: applied=%v err=%v", applied, err)
	}
	accepted, err := f.s.ReadAcceptedProjectContract(f.ctx, f.project)
	if err != nil {
		t.Fatal(err)
	}
	if !accepted.Covers(pending.Digest) || accepted.Contract.Revision != pending.Revision {
		t.Fatalf("the active contract %s is not the revision the owner accepted (%s)", accepted.Digest, pending.Digest)
	}
	if _, found, err := f.s.ReadPendingProjectContract(f.ctx, f.project, ruleLaunch); err != nil || found {
		t.Fatalf("a revision still waits after the Accept: found=%v err=%v", found, err)
	}
	return accepted
}

// requiredRef is contract c's reference to memory record id, if it has one.
func requiredRef(c projectcontext.Contract, id string) (projectcontext.MemoryRef, bool) {
	for _, ref := range c.Required {
		if ref.ID == id {
			return ref, true
		}
	}
	return projectcontext.MemoryRef{}, false
}

// binds reports whether c requires record rec, as it is now, as a binding
// constraint.
func binds(c projectcontext.Contract, rec model.MemoryRecordV2) bool {
	ref, ok := requiredRef(c, rec.ID)
	return ok && ref.Mandatory() && ref.Class == projectcontext.Constraint && ref.Revision == rec.Revision && ref.ContentDigest == rec.ContentDigest
}

// shownAs is how the Accept screen marks rule of contract c:
// projectcontext.RuleConfirmed, RuleBinding or RuleSuggested; "" when the
// screen does not list the rule at all.
func (f *ruleReview) shownAs(t *testing.T, c projectcontext.Contract, rule string) string {
	t.Helper()
	confirmed := f.rt.confirmedInvariants(f.ctx, c)
	for _, shown := range f.rt.labelSuggestedInvariants(f.ctx, c).Invariants {
		if text, status := projectcontext.RuleStatus(shown, confirmed...); text == rule {
			return status
		}
	}
	return ""
}

// The confirmation lands after the owner's Accept was recorded and before it
// is applied (between the page's BeforeAccept and the apply), or the Accept is
// reconciled when the runtime opens. Before the rework the Accept-time re-base
// added the record as context only and applied it, so the accepted rule stayed
// "Suggested (not confirmed)". Now the Accept is not applied: the revision
// with the rule bound is offered (ErrArchitectureMemoryChanged), and the
// owner's Accept of that revision applies.
func TestConfirmedRuleBindsWhenConfirmedAfterAccept(t *testing.T) {
	for _, tc := range []struct {
		name  string
		apply func(*Runtime, context.Context) (bool, error)
	}{
		{"applied at once", func(rt *Runtime, ctx context.Context) (bool, error) { return rt.ApplyOwnerAcceptedProjectContract(ctx) }},
		{"reconciled when the runtime opens", func(rt *Runtime, ctx context.Context) (bool, error) {
			return rt.ReconcileOwnerAcceptedProjectContract(ctx)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRuleReview(t)
			rec := f.docstringRecord(t)
			drafted := f.draft(t, "first", "Plan with the owner", f.inventoryDigest(t), ruleOwn, ruleDocstring)
			f.accept(t, drafted)
			confirmed := f.confirm(t, rec)

			applied, err := tc.apply(f.rt, f.ctx)
			if applied || !errors.Is(err, store.ErrArchitectureMemoryChanged) {
				t.Fatalf("an Accept from before the confirmation must offer the refreshed revision: applied=%v err=%v", applied, err)
			}
			if _, err := f.s.ReadAcceptedProjectContract(f.ctx, f.project); !errors.Is(err, projectcontext.ErrReviewPending) {
				t.Fatalf("a contract became active: %v", err)
			}
			offered := f.waiting(t)
			if offered.Digest == drafted.Digest || offered.Revision != drafted.Revision {
				t.Fatalf("no refreshed revision is offered: drafted %s, waiting %s rev %d", drafted.Digest, offered.Digest, offered.Revision)
			}
			if !binds(offered.Contract, confirmed) {
				t.Fatalf("the offered revision does not bind the confirmed record: %+v", offered.Contract.Required)
			}
			if got := f.shownAs(t, offered.Contract, ruleDocstring); got != projectcontext.RuleConfirmed {
				t.Fatalf("the offered revision shows the confirmed rule as %q", got)
			}
			if got := f.shownAs(t, offered.Contract, ruleOwn); got != projectcontext.RuleBinding {
				t.Fatalf("a rule that restates no confirmed record is shown as %q, want binding", got)
			}
			// The offered revision is settled: opening its review changes nothing.
			if f.refresh(t) {
				t.Fatal("the offered revision was refreshed again although no memory changed")
			}

			accepted := f.acceptAndApply(t, offered)
			if accepted.Digest != offered.Digest {
				t.Fatalf("the active contract %s is not the offered revision %s", accepted.Digest, offered.Digest)
			}
			if !binds(accepted.Contract, confirmed) {
				t.Fatalf("the confirmed record does not bind in the accepted contract: %+v", accepted.Contract.Required)
			}
			if suggested, err := f.s.SuggestedProjectInvariants(f.ctx, f.rt.ProjectID(), accepted.Contract.Invariants); err != nil || len(suggested) != 0 {
				t.Fatalf("the accepted contract still carries a suggested rule: %v %v", suggested, err)
			}
			if got := f.shownAs(t, accepted.Contract, ruleDocstring); got != projectcontext.RuleConfirmed {
				t.Fatalf("the accepted contract shows the confirmed rule as %q", got)
			}
		})
	}
}

// The owner confirms a record no rule of the waiting revision restates: the
// revision is not replaced, its Accept applies at once, the record is carried
// as project context, and the rule that restates another, unconfirmed record
// stays suggested.
func TestUnrelatedRecordConfirmedKeepsWaitingRevision(t *testing.T) {
	f := newRuleReview(t)
	rec := f.docstringRecord(t)
	other := ownerTestMemory(t, f.rt, "MEM-agent-deploy", func(m *model.MemoryRecordV2) {
		m.Title = "Deploy note"
		m.Body = "Deployments happen on Fridays."
	})
	drafted := f.draft(t, "first", "Plan with the owner", f.inventoryDigest(t), ruleOwn, ruleDocstring)
	other = f.confirm(t, other)

	if f.refresh(t) {
		t.Fatal("an unrelated confirmation replaced the waiting revision")
	}
	waiting := f.waiting(t)
	if waiting.Digest != drafted.Digest || waiting.MemoryRefreshed {
		t.Fatalf("the waiting revision changed: drafted %s, waiting %s refreshed=%v", drafted.Digest, waiting.Digest, waiting.MemoryRefreshed)
	}
	if got := f.shownAs(t, waiting.Contract, ruleDocstring); got != projectcontext.RuleSuggested {
		t.Fatalf("the rule that restates an unconfirmed record is shown as %q", got)
	}

	accepted := f.acceptAndApply(t, waiting)
	ref, ok := requiredRef(accepted.Contract, other.ID)
	if !ok || ref.Class != projectcontext.ContextOnly {
		t.Fatalf("the unrelated confirmed record is not carried as project context: %+v", accepted.Contract.Required)
	}
	if _, ok := requiredRef(accepted.Contract, rec.ID); ok {
		t.Fatalf("the unconfirmed record is required: %+v", accepted.Contract.Required)
	}
	suggested, err := f.s.SuggestedProjectInvariants(f.ctx, f.rt.ProjectID(), accepted.Contract.Invariants)
	if err != nil || len(suggested) != 1 {
		t.Fatalf("the accepted contract's suggested rules: %v %v", suggested, err)
	}
	for _, id := range suggested {
		if id != rec.ID {
			t.Fatalf("the suggested rule restates %s, want %s", id, rec.ID)
		}
	}
	if got := f.shownAs(t, accepted.Contract, ruleDocstring); got != projectcontext.RuleSuggested {
		t.Fatalf("the accepted contract shows the unconfirmed rule as %q", got)
	}
}

// Two rules restate two records. The owner confirms them one after the other
// while the revision waits: each confirmation is picked up, the second on top
// of the first, and the accepted contract binds both.
func TestTwoConfirmedRecordsBindWaitingRevision(t *testing.T) {
	f := newRuleReview(t)
	doc := f.docstringRecord(t)
	money := ownerTestMemory(t, f.rt, "MEM-agent-money", func(m *model.MemoryRecordV2) {
		m.Title = "Money convention"
		m.Body = "All money is integer cents."
	})
	drafted := f.draft(t, "first", "Plan with the owner", f.inventoryDigest(t), ruleOwn, ruleDocstring, ruleMoney)
	for _, rule := range []string{ruleDocstring, ruleMoney} {
		if got := f.shownAs(t, drafted.Contract, rule); got != projectcontext.RuleSuggested {
			t.Fatalf("%q is shown as %q before any confirmation", rule, got)
		}
	}

	doc = f.confirm(t, doc)
	if !f.refresh(t) {
		t.Fatal("the first confirmation was not picked up")
	}
	first := f.waiting(t)
	if !first.MemoryRefreshed || first.Digest == drafted.Digest || !binds(first.Contract, doc) {
		t.Fatalf("the first confirmed record does not bind in the waiting revision: %+v", first.Contract.Required)
	}
	if got := f.shownAs(t, first.Contract, ruleDocstring); got != projectcontext.RuleConfirmed {
		t.Fatalf("the first confirmed rule is shown as %q", got)
	}
	if got := f.shownAs(t, first.Contract, ruleMoney); got != projectcontext.RuleSuggested {
		t.Fatalf("the rule whose record is not confirmed yet is shown as %q", got)
	}

	money = f.confirm(t, money)
	if !f.refresh(t) {
		t.Fatal("the second confirmation was not picked up")
	}
	second := f.waiting(t)
	if !second.MemoryRefreshed || second.Digest == first.Digest || second.Revision != drafted.Revision {
		t.Fatalf("the waiting revision did not pick up the second confirmation: first %s, waiting %s rev %d", first.Digest, second.Digest, second.Revision)
	}
	if !binds(second.Contract, doc) || !binds(second.Contract, money) {
		t.Fatalf("both confirmed records must bind in the waiting revision: %+v", second.Contract.Required)
	}
	if f.refresh(t) {
		t.Fatal("the settled revision was refreshed again although no memory changed")
	}

	accepted := f.acceptAndApply(t, second)
	if accepted.Digest != second.Digest {
		t.Fatalf("the active contract %s is not the revision the page showed (%s)", accepted.Digest, second.Digest)
	}
	if !binds(accepted.Contract, doc) || !binds(accepted.Contract, money) {
		t.Fatalf("both confirmed records must bind in the accepted contract: %+v", accepted.Contract.Required)
	}
	for _, rule := range []string{ruleDocstring, ruleMoney} {
		if got := f.shownAs(t, accepted.Contract, rule); got != projectcontext.RuleConfirmed {
			t.Fatalf("%q is shown as %q in the accepted contract", rule, got)
		}
	}
	if got := f.shownAs(t, accepted.Contract, ruleOwn); got != projectcontext.RuleBinding {
		t.Fatalf("a rule that restates no confirmed record is shown as %q, want binding", got)
	}
}

// The owner confirms the record, the waiting revision binds it, and then the
// owner rejects it after all (a saved record is rejected by retiring it). The
// waiting revision is refreshed again: the record no longer binds, the rule is
// shown as suggested and never as confirmed, and the Accept applies.
func TestConfirmedThenRejectedRuleDoesNotBind(t *testing.T) {
	f := newRuleReview(t)
	rec := f.docstringRecord(t)
	drafted := f.draft(t, "first", "Plan with the owner", f.inventoryDigest(t), ruleOwn, ruleDocstring)
	confirmed := f.confirm(t, rec)
	if !f.refresh(t) {
		t.Fatal("the confirmation was not picked up")
	}
	bound := f.waiting(t)
	if !binds(bound.Contract, confirmed) || f.shownAs(t, bound.Contract, ruleDocstring) != projectcontext.RuleConfirmed {
		t.Fatalf("the confirmed record does not bind in the waiting revision: %+v", bound.Contract.Required)
	}

	retired, err := f.rt.CommandTombstoneMemory(f.ctx, ownerEnvelope(f.rt, confirmed, "reject-rule"), MemoryDecisionRequest{MemoryID: confirmed.ID, ExpectedRevision: confirmed.Revision, ExpectedDigest: confirmed.ContentDigest, Reason: "not our convention after all"})
	if err != nil || retired.Lifecycle != string(model.MemoryTombstoned) {
		t.Fatalf("the owner's rejection of the saved record: %+v %v", retired, err)
	}
	// Until the waiting revision is refreshed, the rule is already not shown
	// as confirmed: its record is not in force.
	if got := f.shownAs(t, bound.Contract, ruleDocstring); got != projectcontext.RuleSuggested {
		t.Fatalf("the rule of a rejected record is shown as %q before the refresh", got)
	}
	if !f.refresh(t) {
		t.Fatal("the rejection was not picked up by the waiting revision")
	}
	waiting := f.waiting(t)
	if !waiting.MemoryRefreshed || waiting.Digest == bound.Digest || waiting.Revision != drafted.Revision {
		t.Fatalf("the waiting revision still is the one that binds the rejected record: bound %s, waiting %s", bound.Digest, waiting.Digest)
	}
	if _, ok := requiredRef(waiting.Contract, rec.ID); ok {
		t.Fatalf("the rejected record is still required: %+v", waiting.Contract.Required)
	}
	if got := f.shownAs(t, waiting.Contract, ruleDocstring); got != projectcontext.RuleSuggested {
		t.Fatalf("the rule of a rejected record is shown as %q", got)
	}
	if f.refresh(t) {
		t.Fatal("the settled revision was refreshed again although no memory changed")
	}

	accepted := f.acceptAndApply(t, waiting)
	if _, ok := requiredRef(accepted.Contract, rec.ID); ok {
		t.Fatalf("the rejected record binds in the accepted contract: %+v", accepted.Contract.Required)
	}
	suggested, err := f.s.SuggestedProjectInvariants(f.ctx, f.rt.ProjectID(), accepted.Contract.Invariants)
	if err != nil || len(suggested) != 1 {
		t.Fatalf("the rule of the rejected record is not carried as suggested: %v %v", suggested, err)
	}
	if got := f.shownAs(t, accepted.Contract, ruleDocstring); got != projectcontext.RuleSuggested {
		t.Fatalf("the accepted contract shows the rule of a rejected record as %q", got)
	}
}

// The owner confirms the record, the waiting revision binds it, and then the
// owner corrects it so that it no longer says what the rule says. The waiting
// revision is refreshed again: the replaced record no longer binds, the
// corrected one is carried as project context, the rule is shown as suggested
// and never as confirmed, and the Accept applies.
func TestConfirmedThenCorrectedRuleDoesNotBind(t *testing.T) {
	f := newRuleReview(t)
	rec := f.docstringRecord(t)
	drafted := f.draft(t, "first", "Plan with the owner", f.inventoryDigest(t), ruleOwn, ruleDocstring)
	confirmed := f.confirm(t, rec)
	if !f.refresh(t) {
		t.Fatal("the confirmation was not picked up")
	}
	bound := f.waiting(t)
	if !binds(bound.Contract, confirmed) || f.shownAs(t, bound.Contract, ruleDocstring) != projectcontext.RuleConfirmed {
		t.Fatalf("the confirmed record does not bind in the waiting revision: %+v", bound.Contract.Required)
	}

	corrected, err := f.rt.CommandEditMemory(f.ctx, ownerEnvelope(f.rt, confirmed, "correct-rule"), MemoryEditRequest{MemoryID: confirmed.ID, ExpectedRevision: confirmed.Revision, ExpectedDigest: confirmed.ContentDigest,
		Title: "Naming convention", Body: "Function names are snake_case and comments are optional."})
	if err != nil || corrected.ID == rec.ID || corrected.PreviousID != rec.ID {
		t.Fatalf("the owner's correction: %+v %v", corrected, err)
	}
	if got := f.shownAs(t, bound.Contract, ruleDocstring); got != projectcontext.RuleSuggested {
		t.Fatalf("the rule of a corrected record is shown as %q before the refresh", got)
	}
	if !f.refresh(t) {
		t.Fatal("the correction was not picked up by the waiting revision")
	}
	waiting := f.waiting(t)
	if !waiting.MemoryRefreshed || waiting.Digest == bound.Digest || waiting.Revision != drafted.Revision {
		t.Fatalf("the waiting revision still is the one that binds the replaced record: bound %s, waiting %s", bound.Digest, waiting.Digest)
	}
	if _, ok := requiredRef(waiting.Contract, rec.ID); ok {
		t.Fatalf("the replaced record is still required: %+v", waiting.Contract.Required)
	}
	if ref, ok := requiredRef(waiting.Contract, corrected.ID); !ok || ref.Class != projectcontext.ContextOnly {
		t.Fatalf("the corrected record, which restates no rule, is not carried as project context: %+v", waiting.Contract.Required)
	}
	if got := f.shownAs(t, waiting.Contract, ruleDocstring); got != projectcontext.RuleSuggested {
		t.Fatalf("the rule of a corrected record is shown as %q", got)
	}
	if f.refresh(t) {
		t.Fatal("the settled revision was refreshed again although no memory changed")
	}

	accepted := f.acceptAndApply(t, waiting)
	if _, ok := requiredRef(accepted.Contract, rec.ID); ok {
		t.Fatalf("the replaced record binds in the accepted contract: %+v", accepted.Contract.Required)
	}
	if ref, ok := requiredRef(accepted.Contract, corrected.ID); !ok || ref.Mandatory() {
		t.Fatalf("the corrected record binds a rule it does not restate: %+v", accepted.Contract.Required)
	}
	if got := f.shownAs(t, accepted.Contract, ruleDocstring); got != projectcontext.RuleSuggested {
		t.Fatalf("the accepted contract shows the rule of a corrected record as %q", got)
	}
}

// After the confirmation was picked up, the planner submits a newer draft that
// it wrote before it knew of the confirmation. The newer draft is the one that
// waits: the older refreshed revision does not come back over it. The newer
// draft picks the confirmation up itself, keeps its own content, and its
// Accept applies with the rule bound.
func TestNewerPlannerDraftPicksUpConfirmedRule(t *testing.T) {
	f := newRuleReview(t)
	rec := f.docstringRecord(t)
	before := f.inventoryDigest(t)
	drafted := f.draft(t, "first", "Plan with the owner", before, ruleOwn, ruleDocstring)
	confirmed := f.confirm(t, rec)
	if !f.refresh(t) {
		t.Fatal("the confirmation was not picked up")
	}
	refreshed := f.waiting(t)
	if !refreshed.MemoryRefreshed || !binds(refreshed.Contract, confirmed) {
		t.Fatalf("the confirmed record does not bind in the waiting revision: %+v", refreshed.Contract.Required)
	}

	const newer = "Plan with the owner, with the newer wording"
	planner := f.draft(t, "second", newer, before, ruleOwn, ruleDocstring)
	if planner.MemoryRefreshed || planner.Digest == refreshed.Digest || planner.Digest == drafted.Digest {
		t.Fatalf("the planner's newer draft does not wait as its own draft: %+v", planner)
	}
	if !f.refresh(t) {
		t.Fatal("the planner's newer draft did not pick up the confirmation")
	}
	waiting := f.waiting(t)
	if !waiting.MemoryRefreshed || waiting.Digest == planner.Digest || waiting.Digest == refreshed.Digest || waiting.Revision != drafted.Revision {
		t.Fatalf("the waiting revision is not the newer draft refreshed: planner %s, older refresh %s, waiting %s", planner.Digest, refreshed.Digest, waiting.Digest)
	}
	if waiting.Purpose != newer {
		t.Fatalf("the waiting revision lost the planner's newer content: %q", waiting.Purpose)
	}
	if !binds(waiting.Contract, confirmed) || f.shownAs(t, waiting.Contract, ruleDocstring) != projectcontext.RuleConfirmed {
		t.Fatalf("the confirmed record does not bind in the newer draft: %+v", waiting.Contract.Required)
	}
	if f.refresh(t) {
		t.Fatal("the settled revision was refreshed again although no memory changed")
	}

	accepted := f.acceptAndApply(t, waiting)
	if accepted.Digest != waiting.Digest || accepted.Contract.Purpose != newer {
		t.Fatalf("the active contract is not the planner's newer draft: %s %q", accepted.Digest, accepted.Contract.Purpose)
	}
	if !binds(accepted.Contract, confirmed) {
		t.Fatalf("the confirmed record does not bind in the accepted contract: %+v", accepted.Contract.Required)
	}
	if got := f.shownAs(t, accepted.Contract, ruleDocstring); got != projectcontext.RuleConfirmed {
		t.Fatalf("the accepted contract shows the confirmed rule as %q", got)
	}
}
