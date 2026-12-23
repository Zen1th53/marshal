package marshal

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/verification"
)

// NotRunCheckBlocks reports whether a check that could not run at all holds
// back review, merge and delivery in this edition.
const NotRunCheckBlocks = verification.NotRunBlocks

// The reasons of a check that did run but whose result does not count. They
// keep holding back a merge: such a check is not one that could not run.
const (
	CheckOutputTooLargeReason = "check output too large"
	CheckChangedSourceReason  = "the check changed the tested source, so its result does not count"
)

// CheckDidNotRun reports a check that could not run at all: its command was
// not found or could not start, or it timed out. A check that ran and failed,
// changed the tested source or flooded its output is not one of these.
func (r CommandRecord) CheckDidNotRun() bool {
	switch r.Cut {
	case CheckCutTimedOut:
		return true
	case "":
		return r.CheckCouldNotRun()
	}
	return false
}

// CheckDidNotRun pairs check result i with its runtime observation.
func (h HandIn) CheckDidNotRun(i int) bool {
	start := len(h.RuntimeObserved) - len(h.CheckResults)
	if start < 0 || h.CheckResults[i].Passed {
		return false
	}
	r := h.RuntimeObserved[start+i]
	return r.Command == h.CheckResults[i].Command && r.CheckDidNotRun()
}

// CheckCouldNotRun reports that the recorded reason of the task's check is
// that it could not run at all, unlike a check nobody ran or one whose result
// does not count.
func (t Task) CheckCouldNotRun() bool {
	if t.OwnerCheckOutcome() != OwnerCheckNotRun {
		return false
	}
	switch reason := t.OwnerCheckLine; {
	case reason == CheckOmittedByOwner, reason == "it did not run on this result", reason == CheckSkippedReason, reason == CheckStoppedByOwner,
		reason == CheckChangedSourceReason, strings.HasPrefix(reason, CheckOutputTooLargeReason):
		return false
	}
	return true
}
