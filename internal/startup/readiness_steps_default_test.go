//go:build governed

package startup_test

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/startup"
)

// TestGovernedIgnoresMarshalSteps: the governed edition does not take the
// Marshal's step log, a directory the Marshal chat may write, as evidence.
func TestGovernedIgnoresMarshalSteps(t *testing.T) {
	root, p := plannerProject(t, "opencode", "opencode", "claude")
	marshalStepsOn(t, root, "opencode")
	if r := startup.ObserveReadiness(context.Background(), p, root, marshal.ReviewPolicy{}, false); r.PlannerRunnable {
		t.Fatalf("step log counted in the governed edition: %+v", r)
	}
}
