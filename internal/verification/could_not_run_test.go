package verification

import "testing"

// A receipt with a check that could not run can be delivered only where such a
// check holds nothing back, and it never counts as passed. A failed check
// beside it always holds the delivery.
func TestReceiptWithACheckThatCouldNotRun(t *testing.T) {
	seal := func(observations ...ChecksOnlyObservation) ChecksOnlyReceipt {
		r := ChecksOnlyReceipt{ID: "receipt", Head: "head", Tree: "tree", Observations: observations}
		r.Digest = r.ComputeDigest()
		return r
	}
	passed := ChecksOnlyObservation{ID: "a#0", Status: StatusPass}
	notRun := ChecksOnlyObservation{ID: "a#1", Status: StatusCouldNotRun, ExitCode: 127, Reason: "tool: not found"}
	failed := ChecksOnlyObservation{ID: "a#2", Status: StatusFail, ExitCode: 1}
	if r := seal(passed); !r.Passed() {
		t.Fatal("a receipt whose check passed is refused")
	}
	if r := seal(passed, notRun); r.DeliveryEligible() == NotRunBlocks || r.Passed() || !r.HasSkippedChecks() {
		t.Errorf("one could not run: deliverable %v, passed %v", r.DeliveryEligible(), r.Passed())
	}
	if r := seal(notRun, failed); r.DeliveryEligible() {
		t.Error("a failed check beside it is delivered")
	}
}
