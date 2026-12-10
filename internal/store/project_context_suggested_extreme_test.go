//go:build !governed

package store

import (
	"slices"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/verification"
)

func hasObligation(list []string, id string) bool {
	return slices.Contains(list, id)
}

// A rule that no memory record restates: the fixture's own confirmed records
// restate invariant 0, so only this one drops out of the live standing.
const extraInvariant = "Quarantine zebra imports before release"

// Called by architectureFixture just before it accepts the revision that adds
// extraInvariant, so a test can save memory that exists at acceptance.
var beforeRevisionAccept func(*Store, projectcontext.ProjectBinding)

// The final check has no Auto/Manual branch: the standing is read from the
// frozen row in both modes, so no per-mode test exists.

func ruleRecord(project projectcontext.ProjectBinding, id string, lifecycle model.MemoryLifecycle, authority model.MemoryAuthority, body string) model.MemoryRecordV2 {
	now := time.Now().UTC()
	rec := model.MemoryRecordV2{ID: id, ProjectID: project.StorageID, Revision: 1, Kind: model.MemoryKindDecision, Lifecycle: lifecycle, Authority: authority,
		Confidence: model.ConfidenceInferred, Title: "Rule " + id, Body: body, Scope: "project", ScopeID: project.StorageID,
		ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "agent", Reference: "planner"}}
	rec.ContentDigest = rec.CanonicalDigest()
	return rec
}

func saveRule(t *testing.T, s *Store, project projectcontext.ProjectBinding, id string, lifecycle model.MemoryLifecycle, authority model.MemoryAuthority, body string) model.MemoryRecordV2 {
	t.Helper()
	rec := ruleRecord(project, id, lifecycle, authority, body)
	if err := s.WriteMemoryV2(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func setLifecycle(t *testing.T, s *Store, rec model.MemoryRecordV2, lifecycle model.MemoryLifecycle) {
	t.Helper()
	if _, err := s.UpdateMemory(t.Context(), rec.ProjectID, rec.ID, rec.Revision, func(m *model.MemoryRecordV2) error { m.Lifecycle = lifecycle; return nil }); err != nil {
		t.Fatal(err)
	}
}

func finalObligations(t *testing.T, s *Store, a ProjectContextAdmission, o ProjectArchitectureObservation, e verification.BundleEnvelope) ProjectArchitectureReviewInput {
	t.Helper()
	in, err := s.ReadProjectArchitectureReview(t.Context(), a, o.VerificationID, o.VerificationVersion, e)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func restating(extra string) string { return "Project convention: " + extra }

// A rule not suggested at acceptance stays enforced, whatever later happens to
// the memory that restates it. These fail against the live recompute.
func TestAcceptedRuleNotSuggestedStaysEnforced(t *testing.T) {
	cases := map[string]func(*testing.T, *Store, projectcontext.ProjectBinding, model.MemoryRecordV2){
		"retired": func(t *testing.T, s *Store, _ projectcontext.ProjectBinding, r model.MemoryRecordV2) {
			setLifecycle(t, s, r, model.MemoryTombstoned)
		},
		"rejected": func(t *testing.T, s *Store, _ projectcontext.ProjectBinding, r model.MemoryRecordV2) {
			setLifecycle(t, s, r, model.MemoryRejected)
		},
		"corrected": func(t *testing.T, s *Store, p projectcontext.ProjectBinding, r model.MemoryRecordV2) {
			fixed := ruleRecord(p, "MEM-corrected", model.MemoryCandidate, model.AuthorityAgent, "Something else entirely")
			if _, _, err := s.ReviseMemory(t.Context(), r.ProjectID, r.ID, r.Revision, r.ContentDigest, fixed); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, act := range cases {
		t.Run(name, func(t *testing.T) {
			s, a, o, e, _ := architectureFixture(t, false, true)
			p := a.Binding.Project
			rec := saveRule(t, s, p, "MEM-owner-rule", model.MemoryDurable, model.AuthorityOperator, restating(extraInvariant))
			act(t, s, p, rec)
			if !hasObligation(finalObligations(t, s, a, o, e).Obligations, "invariant:1") {
				t.Fatal("a withdrawn record dropped an accepted rule")
			}
		})
	}
}

// Rewritten (it used to assert the opposite): an agent candidate saved after
// acceptance no longer drops an accepted rule from the final check.
func TestFinalCheckDoesNotEnforceRuleFromUnconfirmedMemory(t *testing.T) {
	s, a, o, e, _ := architectureFixture(t, false, true)
	saveRule(t, s, a.Binding.Project, "MEM-late", model.MemoryCandidate, model.AuthorityAgent, restating(extraInvariant))
	if !hasObligation(finalObligations(t, s, a, o, e).Obligations, "invariant:1") {
		t.Fatal("a later candidate dropped an accepted rule")
	}
}

// A rule suggested at acceptance stays unenforced (full freeze) whatever later
// happens, until a new revision is accepted; the activation records it.
func TestAcceptedRuleSuggestedStaysUnenforced(t *testing.T) {
	for _, name := range []string{"rejected", "confirmed", "another confirmed record"} {
		t.Run(name, func(t *testing.T) {
			var cand model.MemoryRecordV2
			beforeRevisionAccept = func(s *Store, p projectcontext.ProjectBinding) {
				cand = saveRule(t, s, p, "MEM-cand", model.MemoryCandidate, model.AuthorityAgent, restating(extraInvariant))
			}
			t.Cleanup(func() { beforeRevisionAccept = nil })
			s, a, o, e, _ := architectureFixture(t, false, true)
			if hasObligation(finalObligations(t, s, a, o, e).Obligations, "invariant:1") {
				t.Fatal("a suggested rule is enforced at acceptance")
			}
			var origin, suggested string
			if err := s.db.QueryRowContext(t.Context(), `SELECT origin,suggested_json FROM extreme_project_contract_rule_standing WHERE project_id=? ORDER BY revision DESC`, a.Binding.Project.CanonicalID).Scan(&origin, &suggested); err != nil {
				t.Fatal(err)
			}
			if origin != "activate" || suggested != "[1]" {
				t.Fatalf("recorded standing = %s %s", origin, suggested)
			}
			switch name {
			case "rejected":
				setLifecycle(t, s, cand, model.MemoryRejected)
			case "confirmed":
				if _, err := s.UpdateMemory(t.Context(), cand.ProjectID, cand.ID, cand.Revision, func(m *model.MemoryRecordV2) error {
					m.Lifecycle, m.Authority = model.MemoryDurable, model.AuthorityOperator
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			default:
				saveRule(t, s, a.Binding.Project, "MEM-other", model.MemoryDurable, model.AuthorityOperator, restating(extraInvariant))
				setLifecycle(t, s, cand, model.MemoryRejected)
			}
			if name == "rejected" {
				if hasObligation(finalObligations(t, s, a, o, e).Obligations, "invariant:1") {
					t.Fatal("a suggested rule became enforced without a new revision")
				}
				return
			}
			// A confirmed record changes the reviewed inventory, so the final
			// check itself waits for a new review; the reader is asserted directly.
			acc, err := s.ReadAcceptedProjectContract(t.Context(), a.Binding.Project)
			if err != nil {
				t.Fatal(err)
			}
			got, err := acceptedSuggestedInvariants(t.Context(), s.db, acc.Contract)
			if _, ok := got[1]; err != nil || !ok {
				t.Fatalf("a suggested rule became enforced without a new revision: %v %v", got, err)
			}
		})
	}
}

// A contract accepted before this change is frozen at the first freeze, from
// memory as it is then; a second freeze changes nothing.
func TestFreezeAcceptedRuleStandingLegacy(t *testing.T) {
	s, a, o, e, _ := architectureFixture(t, false, true)
	if _, err := s.db.ExecContext(t.Context(), `DROP TABLE extreme_project_contract_rule_standing`); err != nil {
		t.Fatal(err)
	}
	cand := saveRule(t, s, a.Binding.Project, "MEM-legacy", model.MemoryCandidate, model.AuthorityAgent, restating(extraInvariant))
	if err := s.FreezeAcceptedRuleStanding(t.Context()); err != nil {
		t.Fatal(err)
	}
	setLifecycle(t, s, cand, model.MemoryRejected)
	got := finalObligations(t, s, a, o, e).Obligations
	if hasObligation(got, "invariant:1") || !hasObligation(got, "invariant:0") {
		t.Fatalf("frozen standing not kept: %v", got)
	}
	if err := s.FreezeAcceptedRuleStanding(t.Context()); err != nil {
		t.Fatal(err)
	}
	var n int
	var origin string
	if err := s.db.QueryRowContext(t.Context(), `SELECT count(*),min(origin) FROM extreme_project_contract_rule_standing`).Scan(&n, &origin); err != nil || n != 1 || origin != "upgrade" {
		t.Fatalf("rows=%d origin=%s err=%v", n, origin, err)
	}
}

// The read-only and the write final check give the same digest for a retired record.
func TestRuleStandingReadOnlyAndWriteAgree(t *testing.T) {
	s, a, o, e, _ := architectureFixture(t, false, true)
	rec := saveRule(t, s, a.Binding.Project, "MEM-owner-rule", model.MemoryDurable, model.AuthorityOperator, restating(extraInvariant))
	setLifecycle(t, s, rec, model.MemoryTombstoned)
	in := finalObligations(t, s, a, o, e)
	if !hasObligation(in.Obligations, "invariant:1") {
		t.Fatal("retired record dropped the rule")
	}
	o.InputDigest = in.Digest
	if _, err := s.CommitProjectArchitectureCompatibility(t.Context(), a, o, e); err != nil {
		t.Fatal("write path disagrees with the read-only digest:", err)
	}
}
