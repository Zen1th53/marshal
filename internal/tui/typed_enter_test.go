package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// Text typed on the Board and an Enter long after it answer no card. The
// card's own key, then Enter, still does.
func TestEnterAfterTypedTextAnswersNoCard(t *testing.T) {
	ctx := t.Context()
	w, _ := dvPausedWorkspace(t)
	dvWaitPaused(t, w)
	w.paintHome(boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}, 120, 40)
	if w.boardUI.homePauseRev == "" {
		t.Fatal("no paused card on the Board")
	}
	at := time.Now().Add(time.Minute)
	w.typedOnBoard(at)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at.Add(time.Minute)})
	if got := dvOutput(w); got != boardTypedEnterNote || w.typing.settle != nil {
		t.Fatalf("Enter after typed text: %q", got)
	}
	// A second Enter is no more the card's key than the first.
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at.Add(2 * time.Minute)})
	if w.typing.settle != nil {
		t.Fatal("the second Enter answers the card")
	}
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'y', At: at.Add(3 * time.Minute)})
	if w.typing.ask == nil {
		t.Fatalf("y asked nothing: %q", dvOutput(w))
	}
	w.typing.ask = nil
	// Esc ends what was typed: an Enter is a key press again.
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEsc, At: at.Add(4 * time.Minute)})
	if w.typing.text {
		t.Fatal("Esc did not end the typed text")
	}
}

// A key typed in the chat is masked in the terminal like on the Web Board, and
// the chat keeps the exact text for the comparison with the host's record.
func TestChatMasksATypedKey(t *testing.T) {
	const key = "sk-ant-api03-Zq7RkW2mNf8TxL4pVb9HsD3cYg6JuE1aQo5iKt0wMzSYNTHETICxxAA"
	var v chat.View
	v.Append(chat.Entry{Role: chat.You, Text: "My key is " + key + " keep it."})
	lines, _, _ := v.Render(200, 20, chatStyle(NewTheme(ThemeNoColor, true, true), nil))
	shown := strings.Join(lines, "\n")
	if strings.Contains(shown, key) || !strings.Contains(shown, "My key is [REDACTED") || !strings.Contains(shown, "keep it.") {
		t.Fatalf("shown:\n%s", shown)
	}
	if v.Entries()[0].Text != "My key is "+key+" keep it." {
		t.Fatal("the entry lost its text")
	}
}

// A failed check names the provider, the cause and what to do.
func TestFailedProviderCheckSaysWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: Antigravity CLI lacks required flag --mode", model.ErrUnavailable), "lacks required flag --mode"},
		{fmt.Errorf("%w: probe: %w", model.ErrUnavailable, context.DeadlineExceeded), "did not answer Marshal's check in time"},
	} {
		got := plainCommandError("/harness verify agy", failedCheckError("agy", tc.err))
		if !strings.Contains(got, tc.want) || !strings.Contains(got, "/harness verify agy") || strings.Contains(got, "Restart") {
			t.Errorf("%v: %q", tc.err, got)
		}
	}
	if got := plainCommandError("/harness verify agy", failedCheckError("agy", errNoRuntime)); !strings.Contains(got, "Restart Marshal") {
		t.Errorf("no runtime: %q", got)
	}
}
