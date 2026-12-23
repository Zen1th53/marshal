//go:build governed

package tui

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A key during the opening ends it and does nothing else, unless a sign-in
// request stands there: then the key answers it.
func TestKeyDuringTheOpeningAnswersASignInRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	w, _, done := signInRequest(t, ctx)
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.homeBoard = true
	w.opening.mu.Lock()
	w.opening.active, w.opening.done, w.opening.frame = true, false, 1
	w.opening.mu.Unlock()
	w.launch.mu.Lock()
	w.launch.phase = launchChecking
	w.launch.mu.Unlock()
	if !w.openingAnimating() {
		t.Fatal("the opening does not run")
	}
	if lines, _, _ := w.frameLinesFull(120, 40); !strings.Contains(strings.Join(lines, "\n"), "Allow use of your codex sign-in?") {
		t.Fatal("the request is not on the screen")
	}
	w.boardUI.homeYesAt = time.Time{}
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'n'})
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "did not allow") {
			t.Fatalf("the check ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the key only ended the opening")
	}
}
