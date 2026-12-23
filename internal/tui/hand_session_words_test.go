package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// In a conversation of the owner's own a mistyped command is sent to nobody.
// The line names the command that was meant when one is near.
func TestMistypedCommandInOwnConversation(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho 2.1.329\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	w, _ := realControlWorkspace(t, "SESSION-own-words", false)
	var out bytes.Buffer
	w.terminal = &Terminal{isTerm: true, out: &out, inFd: -1, outFd: -1}
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	fake := newFakeChatTransport()
	standInProvider(t, func(string) (chattransport.Transport, error) { return fake, nil })
	if _, err := w.openProviderCommand(t.Context(), "claude", []string{"--", "hello there"}); err != nil {
		t.Fatal(err)
	}
	chatWaitFor(t, "the first message", func() bool { return slices.Contains(fake.sentTurns(), "hello there") })
	fake.events <- chattransport.Event{Kind: chattransport.EventText, Text: "good day"}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult}
	for _, c := range []struct{ typed, want string }{
		{"/modle", "Neither Claude nor Marshal has a command /modle here. Did you mean /model? Nothing was sent."},
		{"/efort", "Did you mean /effort? Nothing was sent."},
		{"/zzzzqqqq", "has a command /zzzzqqqq here. /help lists what Claude offers."},
	} {
		w.handleHandKey(t.Context(), KeyEvent{Type: KeyCtrlU})
		for _, r := range c.typed {
			w.handleHandKey(t.Context(), KeyEvent{Type: KeyRune, Rune: r})
		}
		// The first Enter can close the menu of commands.
		chatWaitFor(t, c.want, func() bool {
			w.handleHandKey(t.Context(), KeyEvent{Type: KeyEnter})
			lines, _, _ := w.frameLines(160, 40)
			return strings.Contains(strings.Join(strings.Fields(StripANSI(strings.Join(lines, " "))), " "), c.want)
		})
	}
	if got := fake.sentTurns(); len(got) != 1 {
		t.Fatalf("the provider got %q", got)
	}
}
