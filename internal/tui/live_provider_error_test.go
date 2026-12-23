//go:build linux

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// What the provider says when it ends with an error is on the Board, and the
// owner's next step with it.
func TestLiveProviderErrorReachesTheBoard(t *testing.T) {
	const reason = "This model is hosted outside Europe. Select Global in provider settings"
	w, _ := realControlWorkspace(t, "SESSION-live-error", false)
	w.homeBoard = true
	w.theme = NewTheme(ThemeNoColor, true, false)
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.endOpening()
	withChatHost(t, w)
	fake := hostedFake(t, w)
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	fake.events <- chattransport.Event{Kind: chattransport.EventExit, IsError: true, Text: reason}
	chatWaitFor(t, "the error", func() bool { return strings.Contains(w.boardV2().Chat.Error, "Select Global") })
	b := w.boardV2()
	if b.Top.State != "YOUR TURN" || !strings.Contains(b.NowLine.FromYou, "Select Global") {
		t.Fatalf("state %q, from you %q", b.Top.State, b.NowLine.FromYou)
	}
	if text := frameText(w, 170, 45); !strings.Contains(text, "Select Global") {
		t.Fatalf("the Board does not show the error:\n%s", text)
	}
}
