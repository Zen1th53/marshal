//go:build linux

package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// After a command the Board's editor has TYPE. The provider's functions work
// from it as they do from the conversation's own editor.
func TestProviderFunctionsFromTheBoardEditor(t *testing.T) {
	w, h, _ := offeredComposer(t, control.SessionFacts{
		Provider: "claude",
		Commands: []control.ProviderCommand{{Name: "compact", Description: "shorten"}, {Name: "goal", Description: "its own goal"}},
		Model:    control.Choices{Current: "fast", Options: []control.Choice{{ID: "fast", Name: "Fast"}, {ID: "deep", Name: "Deep"}}},
	})
	consoleViewCommand(t, w, t.Context(), "/view console")
	w.frameLinesFull(120, 40)
	w.focusNativeChat(false)
	w.composer.SetText("half a thought")
	w.handleDockedChatKey(t.Context(), KeyEvent{Type: KeyAltP, Raw: []byte("\x1bp")})
	if text, _, _ := w.composerDraft(); text != "half a thought" || w.composer.Text() != "" || !strings.Contains(composerText(w), "Esc changes nothing") {
		t.Fatalf("Alt+P left %q and %q\n%s", text, w.composer.Text(), composerText(w))
	}
	w.handleDockedChatKey(t.Context(), KeyEvent{Type: KeyEsc})

	w.focusNativeChat(false)
	if got := w.boardProviderCommands("/"); len(got) != 1 || !strings.Contains(got["/compact"], "shorten") {
		t.Fatalf("offered %v", got)
	}
	for _, line := range []string{"/goal x", "/nothing", "words"} {
		if w.runProviderLine(t.Context(), line) {
			t.Errorf("%q went to the provider", line)
		}
	}
	if !w.runProviderLine(t.Context(), "/compact now") {
		t.Fatal("the provider's own command stayed with Marshal")
	}
	want := control.SessionOperation(control.RunProviderCommand{Command: "compact", Arguments: "now"})
	chatWaitFor(t, "the command", func() bool { return slices.Contains(h.operations(), want) })
	if text, _, _ := w.composerDraft(); text != "half a thought" {
		t.Errorf("the draft became %q", text)
	}
}

// A message entered while another conversation opens goes to that one, or comes
// back with the reason. The old conversation never gets it.
func TestEnterWhileAnotherConversationOpens(t *testing.T) {
	for _, opens := range []bool{true, false} {
		w, _, old := boardWithNativeChat(t)
		w.uiEvents = make(chan func(), 8)
		w.focusNativeChat(true)
		done := w.holdSaidForChoice()
		for _, r := range "Hello" {
			w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyRune, Rune: r})
		}
		w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyEnter})
		if got := lastOutput(w); got != sayChoosingNote {
			t.Fatalf("Enter says %q", got)
		}
		next := newFakeChatTransport()
		if opens {
			w.attachNativeChat(next, w.runtime.ProjectRoot(), nil, nil, nil, nil, "", false)
		}
		done()
		for len(w.uiEvents) > 0 {
			(<-w.uiEvents)()
		}
		if opens {
			chatWaitFor(t, "the message", func() bool { return slices.Equal(next.sentTurns(), []string{"Hello"}) })
		} else if text, _, _ := w.composerDraft(); text != "Hello" || !strings.HasPrefix(lastOutput(w), "Not sent: ") {
			t.Errorf("draft %q, answer %q", text, lastOutput(w))
		}
		if got := old.sentTurns(); len(got) != 0 {
			t.Errorf("the old conversation got %q", got)
		}
		if saved, err := pendingPasteIntents(w.providerRoot()); err != nil || !opens && len(saved) != 0 {
			t.Errorf("still saved: %+v, %v", saved, err)
		}
	}
}

// After a delivery a question makes the top line YOUR TURN. "What next?" alone
// belongs to the finished run.
func TestTopLineAfterADelivery(t *testing.T) {
	run := flowRun(marshal.Closed, 1, 1, 0)
	run.Settings.WorkMode = marshal.WorkModeManual
	in := flowWith(run, nil, nil)
	in.manual, in.lastRun = true, true
	in.v.next = &nextCard{RunID: "R-1"}
	if got := flowTop(in).State; got != "READY" {
		t.Errorf("delivered: %s", got)
	}
	in.v.ask = &askCard{Question: "Which colour do you want?"}
	if got := flowTop(in).State; got != "YOUR TURN" {
		t.Errorf("with a question: %s", got)
	}
}
