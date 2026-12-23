package tui

import (
	"os"
	"testing"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// The first terminal saves its engine in a file, which wakes nobody. A Board
// that is already open finds the choice at its next look, and what it learned
// itself after that is not taken back by the file.
func TestOpenBoardFindsTheEngineAnotherWindowSaved(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	lead := func() string {
		w.v2m.mu.Lock()
		defer w.v2m.mu.Unlock()
		return w.v2m.probe.Lead
	}
	w.followPlannerChoice()
	if got := lead(); got != "" {
		t.Fatalf("nobody has chosen, and the Board says %q", got)
	}
	save := func(provider string) {
		t.Helper()
		if err := os.MkdirAll(statepath.Path(w.workDir), 0o700); err != nil {
			t.Fatal(err)
		}
		other := NewWorkspace(nil, "demo", "another-window")
		defer other.Close()
		if err := other.savePlannerChoice(w.workDir, provider); err != nil {
			t.Fatal(err)
		}
	}
	save("codex")
	before := w.boardRevision.Load()
	w.followPlannerChoice()
	if got := lead(); got != "codex" || w.boardRevision.Load() == before {
		t.Fatalf("the Board says %q, drawn again: %v", got, w.boardRevision.Load() != before)
	}
	save("claude")
	before = w.boardRevision.Load()
	w.followPlannerChoice()
	if got := lead(); got != "codex" || w.boardRevision.Load() != before {
		t.Fatalf("a known engine was replaced by the file: %q", got)
	}
}
