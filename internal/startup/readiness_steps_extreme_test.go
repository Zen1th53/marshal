//go:build !governed

package startup_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/startup"
)

// TestMarshalStepsProveTheWorkingMarshal: OpenCode binds no conversation, so
// in the default edition the Marshal's step log, whose session opens on the
// Marshal's first MARSHAL tool call, proves the provider ran a model. A
// session on another provider proves nothing.
func TestMarshalStepsProveTheWorkingMarshal(t *testing.T) {
	root, p := plannerProject(t, "opencode", "opencode", "claude")
	marshalStepsOn(t, root, "opencode")
	r := startup.ObserveReadiness(context.Background(), p, root, marshal.ReviewPolicy{}, false)
	if !r.PlannerRunnable || strings.Contains(r.Blocker, "has not been checked") && strings.Contains(r.Blocker, "opencode") {
		t.Fatalf("working OpenCode Marshal reported unchecked: %+v", r)
	}
	root, p = plannerProject(t, "opencode", "opencode", "claude")
	marshalStepsOn(t, root, "codex")
	if r := startup.ObserveReadiness(context.Background(), p, root, marshal.ReviewPolicy{}, false); r.PlannerRunnable {
		t.Fatalf("a session on another provider counted: %+v", r)
	}
}
