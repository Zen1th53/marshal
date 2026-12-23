package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// leaveQuestion writes the question file of a turn that ended age ago.
func leaveQuestion(t *testing.T, w *Workspace, name, question string, age time.Duration) string {
	t.Helper()
	path := statepath.Path(w.providerRoot(), "proposals", name+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const ask = `{"action":"ask","question":%q,"choices":"[{\"key\":\"enter\",\"label\":\"Yes\"},{\"key\":\"n\",\"label\":\"No\"}]"}`
	if err := os.WriteFile(path, fmt.Appendf(nil, ask, question), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

// Two turns end before the window looks, and it is told only the newest
// (TestViewTellsTheNewestOfTwoTurnsItMissed). The question files of both are
// read then, also when no window was open; the newer question is asked.
func TestQuestionsOfMissedTurnsAreRead(t *testing.T) {
	for name, open := range map[string]bool{"window open": true, "no window": false} {
		t.Run(name, func(t *testing.T) {
			w, _ := realControlWorkspace(t, "SESSION-missed-turns", false)
			w.screen = NewScreen(nil)
			if open {
				openChat(t, w, "codex", "session-1", nil)
			}
			files := []string{
				leaveQuestion(t, w, "z-first", "Keep the old layout?", 2*time.Minute),
				leaveQuestion(t, w, "a-second", "Keep the new layout?", time.Minute),
			}
			if open {
				openedChat(t, w).events <- chattransport.Event{Kind: chattransport.EventResult, TurnID: "two"}
			} else {
				openChat(t, w, "codex", "session-1", nil)
			}
			chatWaitFor(t, "the newer question", func() bool {
				ask := w.currentAsk()
				return ask != nil && ask.Question == "Keep the new layout?"
			})
			for _, file := range files {
				if _, err := os.Stat(file + ".consumed"); err != nil {
					t.Errorf("a question file was not read: %v", err)
				}
			}
		})
	}
}
