package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// A project that saved the provider's own terminal as its chat view opens
// the drawn chat; the owner is told once that the saved choice is ignored.
func TestRetiredChatViewIsExplainedOnce(t *testing.T) {
	for saved, lines := range map[string]int{"tmux\n": 1, "native\n": 0, "": 0} {
		w := emptyBoardWorkspace(t)
		root := w.providerRoot()
		if saved != "" {
			path := statepath.Path(root, chatViewSetting)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(saved), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if !w.nativeChatWanted() {
			t.Fatalf("saved view %q turned the drawn chat off", saved)
		}
		w.explainRetiredChatView(root)
		if got := strings.Count(w.GetUIState().LastOutput, retiredChatViewLine); got != lines {
			t.Fatalf("saved view %q: explained %d times, want %d", saved, got, lines)
		}
		w.RecordActivity("later")
		w.explainRetiredChatView(root)
		if got := w.GetUIState().LastOutput; strings.Count(got, retiredChatViewLine) != lines {
			t.Fatalf("saved view %q explained again: %q", saved, got)
		}
		w.Close()
	}
}
