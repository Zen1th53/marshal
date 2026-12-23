package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// While a chat is replaced, what only the Board's line can hold stays there: a
// command, a folded paste, a line with an open list. Plain words move on.
func TestReplacedChatTakesOnlyPlainWords(t *testing.T) {
	paste := strings.Repeat("one line\n", pasteCollapseLines+2)
	for _, tc := range []struct {
		name  string
		typed func(*Workspace)
		text  string
		moves bool
	}{
		{"words", func(w *Workspace) { w.composer.SetText("half a sentence") }, "half a sentence", true},
		{"a command", func(w *Workspace) { w.composer.SetText("/marshal mo") }, "/marshal mo", false},
		{"a paste", func(w *Workspace) { w.composer.SetText(""); w.composer.insertPaste(paste) }, "", false},
		{"an open list", func(w *Workspace) { w.composer.SetText("half a sentence"); w.completionOpen = true }, "half a sentence", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, runtime, _ := boardWithNativeChat(t)
			w.focusNativeChat(true)
			if err := w.stopChatForRestart("")(context.Background()); err != nil {
				t.Fatal(err)
			}
			tc.typed(w)
			want := tc.text
			if want == "" {
				want = w.composer.Text()
			}
			w.attachNativeChat(newFakeChatTransport(), runtime.ProjectRoot(), nil, nil, nil, nil, "", false)
			line, inChat := w.composer.Text(), chatDraftText(w)
			if tc.moves && (inChat != want || line != "") || !tc.moves && (line != want || inChat != "" || w.nativeChatFocused()) {
				t.Fatalf("the line has %q, the chat %q, want %q moved: %v", line, inChat, want, tc.moves)
			}
			if strings.HasPrefix(tc.name, "a paste") && w.composer.PendingPastes() != 1 {
				t.Fatal("the pasted text was lost")
			}
		})
	}
}

// The next provider does not start: the words stay in the Board's line, which
// keeps the keyboard, and go to the chat that starts later.
func TestTypingWaitsForAChatThatStartsLater(t *testing.T) {
	w, runtime, _ := boardWithNativeChat(t)
	w.focusNativeChat(true)
	w.chat.mu.Lock()
	w.chat.view.SetDraft("half a ", 7)
	w.chat.mu.Unlock()
	if err := w.stopChatForRestart("")(context.Background()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		w.followTyping() // the terminal loop looks again and no chat is there
	}
	if got := w.composer.Text(); got != "half a " || !w.composing() {
		t.Fatalf("the line has %q, has the keys: %v", got, w.composing())
	}
	w.composer.SetText("half a sentence")
	w.attachNativeChat(newFakeChatTransport(), runtime.ProjectRoot(), nil, nil, nil, nil, "", false)
	if got := chatDraftText(w); got != "half a sentence" || !w.nativeChatFocused() {
		t.Fatalf("the chat has %q", got)
	}
}

func chatDraftText(w *Workspace) string {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.view.Text()
}

// The step that y asked about is not offered any more when Enter comes: nothing
// is done, and the Board says why.
func TestEnterAfterTheStepChangedDoesNothing(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	w.screen = NewScreen(nil)
	t.Cleanup(w.Close)
	t.Cleanup(func() { v2Cards.Delete(w) })
	show := func(state marshal.TaskState) {
		run := marshal.Run{State: marshal.Approved, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.Settings{WorkMode: marshal.WorkModeManual, ReworkLimit: 2},
			Tasks: []marshal.Task{{PlanTaskID: "order-1", Title: "Add mul with a test", Worker: "codex", State: state, Files: []string{"calc.py"}}}}
		if state == marshal.HandedIn {
			run.State = marshal.Reviewing
			run.Tasks[0].ResultCommit = "c0ffee"
		}
		w.setMarshalPanel(newMarshalPanel("R-1", "codex", run, ""))
		w.frameLinesFull(120, 40)
	}
	w.homeBoard = true
	w.endOpening()
	show(marshal.HandedIn)
	offered := homePrimaryOf(w.boardV2(), w.homeIn())
	if offered.kind == "" {
		t.Fatal("the fixture offers no step")
	}
	before := w.GetUIState().LastCommand
	w.homeYesKey(t.Context(), KeyEvent{Type: KeyRune, Rune: 'y', At: time.Now()})
	ask := w.typing.ask
	if ask == nil {
		t.Fatalf("y did not ask before %q", offered.label)
	}
	show(marshal.Queued)
	if now := homePrimaryOf(w.boardV2(), w.homeIn()); now.kind == offered.kind && now.label == offered.label {
		t.Fatalf("the fixture still offers %q", now.label)
	}
	ask.act()
	if got := dvOutput(w); got != homeStepChangedNote || w.GetUIState().LastCommand != before {
		t.Fatalf("Enter says %q and ran %q", got, w.GetUIState().LastCommand)
	}
}
