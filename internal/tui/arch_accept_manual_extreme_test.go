//go:build !governed

package tui

import (
	"context"
	"testing"
	"time"
)

// In Manual mode the card never promises that the Marshal plans and starts
// workers by itself: nothing starts before the owner's next order.
func TestArchitectureCardInManualPromisesNothingAutomatic(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "manual-arch-card")
	enableManualPlanningForTest(t, w)
	w.homeBoard = true
	c := &gateContract{ID: "notes", Revision: 1, Digest: "sha256:0123456789ab", Purpose: "A small notes module with a search function.", Submitted: time.Now()}
	w.gateContractSource = func(context.Context) (*gateContract, error) { return c, nil }
	w.refreshGates(t.Context())
	d := w.boardV2().Decision
	if d == nil || d.Kind != decisionArchitecture {
		t.Fatalf("no architecture card: %+v", d)
	}
	found := false
	for _, l := range d.Lines {
		if l.Text == architectureAcceptStarts {
			t.Fatalf("Manual card promises automatic work: %+v", d.Lines)
		}
		found = found || l.Text == architectureAcceptManual
	}
	if !found {
		t.Fatalf("Manual card does not say nothing starts by itself: %+v", d.Lines)
	}
}
