//go:build !governed

package app

import (
	"strings"
	"testing"
)

// A rule the source breaks only in lines the run did not change is a
// pre-existing finding: it does not block delivery, and it stays visible. A
// break in a line the run changed still fails. Before, Cart.add_item's old
// missing docstring failed a goal that only added discount().
func TestFinalCheckCountsRuleBrokenOnlyInUntouchedCodeAsPreexisting(t *testing.T) {
	diff := "diff --git a/cart.py b/cart.py\n--- a/cart.py\n+++ b/cart.py\n@@ -20,0 +21,6 @@ class Cart:\n+    def discount(self, percent):\n" +
		"diff --git a/test_cart.py b/test_cart.py\n--- /dev/null\n+++ b/test_cart.py\n@@ -0,0 +1,12 @@\n+import unittest\n"
	changed := parseChangedLines(diff)
	if got := changed["cart.py"]; len(got) != 1 || got[0] != [2]int{21, 26} {
		t.Fatalf("changed lines: %v", changed)
	}
	assessments := []requiredArchitectureAssessment{
		{ObligationID: "invariant:0", Status: "FAIL", Reason: "Cart.add_item has no docstring", EvidenceRefs: []string{"cart.py:8-12"}},
		{ObligationID: "invariant:1", Status: "FAIL", Reason: "discount has no docstring", EvidenceRefs: []string{"cart.py:21"}},
		{ObligationID: "goal:outcome", Status: "FAIL", Reason: "missing", EvidenceRefs: []string{"cart.py:3"}},
		{ObligationID: "invariant:2", Status: "FAIL", Reason: "no source cited", EvidenceRefs: []string{"workspace:abc"}},
		{ObligationID: "invariant:3", Status: "PASS", Reason: "ok", EvidenceRefs: []string{"cart.py:1"}},
	}
	found := markPreexistingAssessments(assessments, changed)
	if len(found) != 1 || found[0].ObligationID != "invariant:0" {
		t.Fatalf("pre-existing findings: %+v", found)
	}
	if assessments[0].Status != "PASS" || !strings.HasPrefix(assessments[0].Reason, preexistingPrefix) || !strings.Contains(assessments[0].Reason, "Cart.add_item") {
		t.Fatalf("untouched break still blocks or lost its reason: %+v", assessments[0])
	}
	for _, i := range []int{1, 2, 3} {
		if assessments[i].Status != "FAIL" {
			t.Fatalf("assessment %d changed: %+v", i, assessments[i])
		}
	}
}

// The Accept screen labels a rule that restates an unconfirmed memory record
// as suggested; the contract itself is not changed.
func TestAcceptScreenLabelsRuleFromUnconfirmedMemoryAsSuggested(t *testing.T) {
	rt := browserContextRuntime(t)
	rec := confirmedTestRecord(t, rt, "MEM-owner-cents", "All money is integer cents.")
	_ = rec
	writeUnconfirmed(t, rt, "MEM-agent-doc", "Function names are snake_case and every public function has a docstring.")
	c := rt.labelSuggestedInvariants(t.Context(), contractWithInvariants(rt, "Every public function has a docstring", "All money is integer cents"))
	if c.Invariants[0] != "Suggested (not confirmed): Every public function has a docstring" || c.Invariants[1] != "All money is integer cents" {
		t.Fatalf("labels: %q", c.Invariants)
	}
}

// The checker may assess a rule the final check does not enforce (it reads
// the contract text); that extra assessment is dropped instead of failing
// the whole check with "the project changed while it was being checked".
func TestFinalCheckIgnoresAssessmentsOfRulesItDoesNotEnforce(t *testing.T) {
	got := canonicalArchitectureAssessments([]requiredArchitectureAssessment{
		{ObligationID: "invariant:0", Status: "PASS"},
		{ObligationID: "invariant:1", Status: "FAIL"},
		{ObligationID: "invariant:0", Status: "FAIL"},
		{ObligationID: "purpose", Status: "PASS"},
	}, []string{"invariant:0", "purpose"})
	if len(got) != 2 || got[0].ObligationID != "invariant:0" || got[0].Status != "PASS" || got[1].ObligationID != "purpose" {
		t.Fatalf("assessments: %+v", got)
	}
}
