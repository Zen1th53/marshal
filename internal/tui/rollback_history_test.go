package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The history names what was restored and not what was only captured.
func TestRollbackHistoryListsWhatWasRestored(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-rollback-history", false)
	say := func(command string) string {
		t.Helper()
		got, err := w.ExecuteCommand(t.Context(), command)
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		return got
	}
	notes := filepath.Join(runtime.ProjectRoot(), "notes.txt")
	if err := os.WriteFile(notes, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	engine := runtime.Execution().Engine()
	restored, err := runtime.Execution().CreateCheckpoint(t.Context(), "", "", "before the notes")
	if err != nil {
		t.Fatal(err)
	}
	if got := say("/rollback history"); !strings.Contains(got, "Nothing was rolled back") {
		t.Fatalf("only captured: %q", got)
	}
	if got := say("/rollback cancel"); !strings.Contains(got, "nothing was changed") {
		t.Fatalf("cancel: %q", got)
	}
	if err := os.WriteFile(notes, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := engine.RestoreVerified(t.Context(), restored.CheckpointID, restored.SnapshotDigest)
	if err != nil {
		t.Fatal(err)
	}
	got := say("/rollback history")
	if !strings.Contains(got, "ROLLBACKS (1,") || !strings.Contains(got, restored.CheckpointID) || !strings.Contains(got, "before the notes") || strings.Contains(got, result.Recovery.CheckpointID) {
		t.Fatalf("after one restore: %q", got)
	}
}
