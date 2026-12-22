package tui

import (
	"maps"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
)

// The host answers a structured conversation by the same rules as the launch
// of the chat, so what they are built from must not differ.
func TestHostAndChatShareTheirRules(t *testing.T) {
	if !maps.Equal(wrapperCommands, app.MarshalWrapperCommands) {
		t.Errorf("the programs that run other programs differ:\n%v\n%v", wrapperCommands, app.MarshalWrapperCommands)
	}
	for _, path := range []string{".marshal/marshal/plan.md", ".marshal/proposals", ".marshal/state.db", "main.go", ".git/config", "../x"} {
		if isMarshalWritableRelPath(path) != app.MarshalPlanningPath(path) {
			t.Errorf("%s", path)
		}
	}
	if surfaceTmuxExecution != surfaceMarshalProcess {
		t.Error("two names for one boundary")
	}
}
