//go:build linux

package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

// The owner's data: undo must never remove what the owner allowed.
func TestUndoNeverTouchesWhatTheOwnerAllowed(t *testing.T) {
	repo := testgit.New(t)
	root := repo.Path()
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.guardTell = func(string) {}
	w.guardSource = func(ctx context.Context) (guardSnapshot, error) { return guardStatusAt(ctx, root) }
	look := func() { w.guardTick(t.Context(), true) }
	write := func(name, text string) {
		t.Helper()
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(tool string, input map[string]any) chattransport.PermissionAsk {
		raw, _ := json.Marshal(input)
		return chattransport.PermissionAsk{ID: tool, ToolName: tool, Input: raw}
	}
	listed := func() []string {
		if a := w.guardAlertNow(); a != nil {
			return a.paths
		}
		return nil
	}
	look()

	// A file by its full path, and a command that names none.
	over := w.guardAllows(ask("Write", map[string]any{"file_path": filepath.Join(root, "notes.txt")}))
	write("notes.txt", "allowed\n")
	look()
	over()
	look()
	over = w.guardAllows(ask("Bash", map[string]any{"command": "make things"}))
	write("made/by-command.txt", "allowed\n")
	look()
	over()
	look()
	if got := listed(); got != nil {
		t.Fatalf("a card for what the owner allowed: %q", got)
	}

	// Nobody allowed these two: a new file, and a later change of an allowed one.
	write("stray.txt", "stray\n")
	write("notes.txt", "changed later\n")
	look()
	if got := listed(); len(got) != 2 || got[0] != "notes.txt" || got[1] != "stray.txt" {
		t.Fatalf("the card lists %q", got)
	}
	alert, prefix, _, _ := w.guardPaint()
	if card := guardDecision(alert, prefix, false, guardUndo{}).card; card.Lines[0].Text != "notes.txt (you allowed it; undo leaves it)" || card.Lines[1].Text != "stray.txt" {
		t.Fatalf("the card says %+v", card.Lines)
	}
	w.guardArm()
	_, _, armed, undo := w.guardPaint()
	if !armed || len(undo.remove) != 1 || undo.remove[0] != "stray.txt" || len(undo.restore) != 0 {
		t.Fatalf("undo would do %+v", undo)
	}
	w.guardDisarm()

	// Allowed after the card came, and no look since: undo still leaves it.
	w.guardAllows(ask("Edit", map[string]any{"file_path": filepath.Join(root, "stray.txt")}))
	if _, _, _, undo := w.guardPaint(); !undo.empty() {
		t.Fatalf("undo offered %+v", undo)
	}
	w.guard.mu.Lock()
	keep := w.guard.untouchable(w.guard.alert, w.guard.last)
	w.guard.mu.Unlock()
	if !keep["stray.txt"] {
		t.Fatal("undo would remove a file that the owner has just allowed")
	}

	// Only an allowed file left: no undo to offer.
	if err := os.Remove(filepath.Join(root, "stray.txt")); err != nil {
		t.Fatal(err)
	}
	look()
	alert, prefix, _, _ = w.guardPaint()
	if card := guardDecision(alert, prefix, false, guardUndo{}).card; len(card.Lines) != 1 || len(card.Refs) != 1 || card.Refs[0] != "guard:K" {
		t.Fatalf("a file the owner allowed is offered for undo: %+v", card)
	}
}

func TestAllowedCallNamesItsFiles(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "real"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]string{
		`{"file_path":"` + root + `/new/a.txt"}`: "new/a.txt",
		`{"file_path":"new/a.txt"}`:              "new/a.txt",
		`{"file_path":"link/a.txt"}`:             "real/a.txt",
		`{"changes":[{"path":"b.txt"}]}`:         "b.txt",
	} {
		got := guardAskedFiles(root, chattransport.PermissionAsk{ToolName: "apply_patch", Input: json.RawMessage(input)})
		if len(got) != 1 || got[0] != filepath.Join(root, want) {
			t.Errorf("%s names %q", input, got)
		}
	}
	if got := guardAskedFiles(root, chattransport.PermissionAsk{ToolName: "Bash", Input: json.RawMessage(`{"command":"x"}`)}); got != nil {
		t.Errorf("a command names %q", got)
	}
}
