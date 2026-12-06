package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// setWorkModeQuietly saves the project's work mode straight to the store,
// without the settings command's chat restart, so a test never reaches a
// tmux pane it did not create.
func setWorkModeQuietly(t *testing.T, w *Workspace, mode marshal.WorkMode) {
	t.Helper()
	st, pid := w.runtime.Store(), w.runtime.ProjectID()
	rec, err := st.GetMarshalSettings(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	rec.Value.WorkMode = mode
	if _, err := st.SetMarshalSettings(t.Context(), pid, rec.Value, rec.Revision); err != nil {
		t.Fatal(err)
	}
}

func setRightsQuietly(t *testing.T, w *Workspace, rights marshal.ExecutionRights) {
	t.Helper()
	st, pid := w.runtime.Store(), w.runtime.ProjectID()
	rec, err := st.GetMarshalSettings(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	rec.Value.ExecutionRights = rights
	if _, err := st.SetMarshalSettings(t.Context(), pid, rec.Value, rec.Revision); err != nil {
		t.Fatal(err)
	}
}

// mfPair reports flag followed by value on argv.
func mfPair(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

// mfCodexSandbox reports the default edition's Codex planner sandbox.
func mfCodexSandbox(args []string) bool {
	return mfPair(args, "--sandbox", "workspace-write") && codexConfigOverrides(args, codexPlannerSandboxConfig)
}
