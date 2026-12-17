//go:build governed

package startup_test

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/startup"
)

// TestGovernedIgnoresMarshalSteps: the governed edition does not take the
// Marshal's step log, a directory the Marshal chat may write, as evidence.
func TestGovernedIgnoresMarshalSteps(t *testing.T) {
	root, _ := plannerProject(t, "opencode", "opencode", "claude")
	marshalStepsOn(t, root, "opencode")
	if startup.MarshalChatAnswered(root, "opencode", time.Now()) {
		t.Fatal("step log counted in the governed edition")
	}
}
