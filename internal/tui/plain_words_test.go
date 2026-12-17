//go:build linux

package tui

import (
	"strings"
	"testing"
)

func activityHas(w *Workspace, needle string) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return strings.Contains(w.state.LastOutput, needle)
}

// The footer's "Opening the architecture…" is removed once the page has
// opened or been accepted, but a newer answer is never wiped.
func TestArchitectureOpeningAnswerIsCleared(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.memoryAnswer(architectureOpening, false)
	w.clearAnswer(architectureOpening)
	w.mu.RLock()
	answer, last := w.answer, w.state.LastOutput
	w.mu.RUnlock()
	if answer != "" || last != "" {
		t.Fatalf("opening answer kept: %q %q", answer, last)
	}
	w.memoryAnswer("something newer", false)
	w.clearAnswer(architectureOpening)
	w.mu.RLock()
	answer = w.answer
	w.mu.RUnlock()
	if answer != "something newer" {
		t.Fatalf("a newer answer was wiped: %q", answer)
	}
}
