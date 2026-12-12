//go:build linux

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/memory/importer"
)

// Nothing is scanned at launch, so the folder gate rests on the exact provider
// folder of this project, not on anything the launch found.
func TestHistoryProposalOnlyForProjectFolders(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-earlier-work-gate")
	for _, provider := range []string{"claude", "codex"} {
		if folder := runtime.EarlierWorkFolder(provider); folder != "" && !w.earlierWorkFolderFound(folder) {
			t.Fatalf("this project's %s history folder is not accepted for a continue request", provider)
		}
	}
	if w.earlierWorkFolderFound(t.TempDir()) {
		t.Fatal("earlier-work folder gate accepted a folder outside this project's history")
	}
	w.observeMarshalProposals(importer.SessionTranscript{Messages: []importer.Message{{Role: "assistant", Content: `MARSHAL_PROPOSAL {"action":"continue","provider":"claude","path":"/outside/history"}`}}})
	w.mu.Lock()
	activity := w.state.LastOutput
	w.mu.Unlock()
	if !strings.Contains(activity, "History proposal deferred") {
		t.Fatalf("outside history proposal not deferred: %q", activity)
	}
}
