//go:build linux && !governed

package tui

import (
	"context"
	"testing"
)

func TestArchitectureCardSaysAcceptIsRequiredForDelivery(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	c := walkContract()
	w.gateContractSource = func(context.Context) (*gateContract, error) { return c, nil }
	w.refreshGates(t.Context())
	d := w.boardV2().Decision
	if d == nil || d.Kind != decisionArchitecture {
		t.Fatalf("no architecture card: %+v", d)
	}
	for _, l := range d.Lines {
		if l.Text == autoArchitectureReviewLine {
			return
		}
	}
	t.Fatalf("the card does not explain acceptance at delivery: %+v", d.Lines)
}
