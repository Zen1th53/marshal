package tui

import (
	"strings"
	"testing"
)

// Opening a deferred architecture card routes to the review without arming
// an acceptance, even before a review session is available.
func TestDeferredArchitectureEnterTwiceAcceptsNothing(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	g := ownerGate{key: "architecture:deferred", kind: decisionArchitecture}
	d := v2Decision{kind: decisionArchitecture, key: g.key, gate: g}
	for i := 0; i < 2; i++ {
		if !w.handleV2DecisionKey(KeyEvent{Type: KeyEnter}, d) || w.v2PlanArmed() != "" ||
			!strings.Contains(dvOutput(w), "No project is open") {
			t.Fatalf("Enter armed %q, answer %q", w.v2PlanArmed(), dvOutput(w))
		}
	}
}
