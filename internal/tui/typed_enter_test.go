package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// Text typed on the Board and an Enter long after it answer no card. The
// card's own key, then Enter, still does.
func TestEnterAfterTypedTextAnswersNoCard(t *testing.T) {
	w, _ := dvPausedWorkspace(t)
	dvWaitPaused(t, w)
	w.paintHome(boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}, 120, 40)
	if w.boardUI.homePauseRev == "" {
		t.Fatal("no paused card on the Board")
	}
	c := newTypingClock(t)
	typeOnBoard(w, c, "please wait with this one", 90*time.Millisecond)
	// Ten seconds later an Enter, and one more: neither is the card's key.
	for range 2 {
		typeOnBoard(w, c, "\n", 90*time.Millisecond)
		if got := dvOutput(w); got != boardTypedEnterNote || !w.boardUI.homeYesAt.IsZero() {
			t.Fatalf("Enter after typed text: %q", got)
		}
	}
	typeOnBoard(w, c, "y", 90*time.Millisecond)
	if w.typing.ask == nil || !w.boardUI.homeYesAt.IsZero() {
		t.Fatalf("y did not ask first: %q", dvOutput(w))
	}
	typeOnBoard(w, c, "\n", 90*time.Millisecond)
	if w.boardUI.homeYesAt.IsZero() || w.typing.text {
		t.Fatalf("y, then Enter, did not answer: %q", dvOutput(w))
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
	if strings.Contains(shown, key) || !strings.Contains(shown, "My key is "+redaction.Marker) || !strings.Contains(shown, "keep it.") {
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

// The host sends Marshal's notices. One from an attached window would be refused
// and open a window that says so.
func TestAttachedWindowSendsNoNotice(t *testing.T) {
	w, _ := attachedWindows(t).open(true)
	w.attached.view = hostView{Host: "h"}
	w.noticeToMarshal(t.Context(), "The run closed.")
	if said := w.sayEchoList(); len(said) != 0 {
		t.Fatalf("the window tried to send it: %+v", said)
	}
}
