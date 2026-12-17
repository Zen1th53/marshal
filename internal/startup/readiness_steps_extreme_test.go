//go:build !governed

package startup_test

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/startup"
)

// TestMarshalStepsProveTheWorkingMarshal: OpenCode binds no conversation, so
// in the default edition the Marshal's step log, whose session opens on the
// Marshal's first MARSHAL tool call, proves the provider ran a model. A
// session on another provider proves nothing.
func TestMarshalStepsProveTheWorkingMarshal(t *testing.T) {
	root, _ := plannerProject(t, "opencode", "opencode", "claude")
	marshalStepsOn(t, root, "opencode")
	if !startup.MarshalChatAnswered(root, "opencode", time.Now()) {
		t.Fatal("missing matching step evidence")
	}
	marshalStepsOn(t, root, "codex")
	if startup.MarshalChatAnswered(root, "opencode", time.Now()) {
		t.Fatal("a session on another provider counted")
	}
}
