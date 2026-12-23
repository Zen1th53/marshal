package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// chooseWorkMode saves the mode and starts the open chat again for it. The
// returned function ends the saving; until then the change is under way.
func chooseWorkMode(t *testing.T, w *Workspace, mode marshal.WorkMode) (saved func()) {
	t.Helper()
	written := w.chatBinding.beginModeWrite()
	return func() {
		setWorkModeQuietly(t, w, mode)
		w.mu.Lock()
		ready := w.setWorkModeLocked(string(mode))
		w.mu.Unlock()
		w.rebriefWorkMode(string(mode), ready)
		written()
	}
}

func openChatFor(t *testing.T, w *Workspace, mode marshal.WorkMode) {
	t.Helper()
	setWorkModeQuietly(t, w, mode)
	w.refreshBoardSettings(t.Context())
	// The first choice is followed beside this: it must not meet the chat.
	chatWaitFor(t, "the first work mode", func() bool { return !w.chatBinding.modeChanging() })
	if err := w.ensureMarshalChat(t.Context()); err != nil || !w.nativeChatActive() {
		t.Fatal("the chat did not open", err)
	}
}

// A chat that was started for the chosen mode goes on. One whose mode is not
// known, because the settings changed while it started, starts again once.
func TestChatStartsAgainOnlyForAnotherWorkMode(t *testing.T) {
	const (
		manual = marshal.WorkModeManual
		auto   = marshal.WorkModeAuto
	)
	for _, tt := range []struct {
		name   string
		during []marshal.WorkMode // saved while the chat starts
		known  string
		choose marshal.WorkMode
		starts int
	}{
		{"the same mode", nil, string(manual), manual, 1},
		{"another mode", nil, string(manual), auto, 2},
		{"changed during the start", []marshal.WorkMode{auto}, "", auto, 2},
		{"changed and changed back during the start", []marshal.WorkMode{auto, manual}, "", manual, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, rt := receiptTestWorkspace(t, "SESSION-mode-known")
			opened := installWorkModeChats(t, w, rt.ProjectRoot())
			during := tt.during
			t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error {
				for _, mode := range during {
					setWorkModeQuietly(t, w, mode)
				}
				during = nil
				return nil
			}))
			openChatFor(t, w, manual)
			if during != nil {
				t.Fatal("the settings did not change during the start")
			}
			if got := w.executionHost.NativeTransport().ChatWorkMode(); got != tt.known {
				t.Fatalf("the chat was started for %q, want %q", got, tt.known)
			}
			setWorkModeQuietly(t, w, tt.choose)
			for range 2 { // the second time the chat is there for this mode
				w.rebriefMarshalChatForMode(t.Context(), string(tt.choose))
			}
			if n := len(opened()); n != tt.starts || !w.nativeChatActive() {
				t.Fatalf("the chat started %d times, want %d; open %v", n, tt.starts, w.nativeChatActive())
			}
			if got := w.executionHost.NativeTransport().ChatWorkMode(); got != string(tt.choose) {
				t.Fatalf("the open chat is for %q, want %q", got, tt.choose)
			}
			if n := strings.Count(ruleActivity(w), "The Marshal chat "); n != tt.starts-1 {
				t.Fatalf("%d lines about a restart, want %d:\n%s", n, tt.starts-1, ruleActivity(w))
			}
			// An older change that comes only now finds the chat of the saved mode.
			older := manual
			if tt.choose == manual {
				older = auto
			}
			w.rebriefMarshalChatForMode(t.Context(), string(older))
			if n := len(opened()); n != tt.starts || !w.nativeChatActive() {
				t.Fatalf("an older change started the chat again: %d starts, want %d", n, tt.starts)
			}
		})
	}
}

// A message written while the work mode changes goes to the chat of the new
// mode, and only there.
func TestMessageDuringAModeChangeReachesTheNewChat(t *testing.T) {
	const words = "Read the parser first."
	w, rt := receiptTestWorkspace(t, "SESSION-mode-message")
	opened := installWorkModeChats(t, w, rt.ProjectRoot())
	openChatFor(t, w, marshal.WorkModeManual)
	saved := chooseWorkMode(t, w, marshal.WorkModeAuto)
	if result := w.webSay(words); result.Status == "refused" {
		t.Fatalf("the message was not taken: %+v", result)
	}
	saved()
	chatWaitFor(t, "a chat for the new mode", func() bool { return len(opened()) == 2 })
	chats := opened()
	for deadline := time.After(10 * time.Second); ; {
		select {
		case got := <-chats[1].sent:
			if !strings.Contains(got, words) {
				continue // Marshal's own notice
			}
		case <-deadline:
			t.Fatal("the new chat did not get the message")
		}
		break
	}
	for _, c := range chats {
		for len(c.sent) > 0 {
			if got := <-c.sent; strings.Contains(got, words) {
				t.Fatalf("the message was sent a second time: %q", got)
			}
		}
	}
}

// Words typed into a chat that is replaced before they are sent come back into
// the input of the new one.
func TestTypedWordsComeBackWhenTheChatIsReplaced(t *testing.T) {
	const words = "Read the parser first."
	w, rt := receiptTestWorkspace(t, "SESSION-mode-typed")
	opened := installWorkModeChats(t, w, rt.ProjectRoot())
	openChatFor(t, w, marshal.WorkModeManual)
	old := w.chatNow()
	saved := chooseWorkMode(t, w, marshal.WorkModeAuto)
	sent := make(chan struct{})
	go func() { defer close(sent); w.sendOwnerChat(t.Context(), old, words) }()
	saved()
	select {
	case <-sent:
	case <-time.After(10 * time.Second):
		t.Fatal("the message still waits after the mode change")
	}
	if w.chatNow() == old || len(opened()) != 2 {
		t.Fatal("the chat was not replaced")
	}
	w.chat.mu.Lock()
	input, entries := w.chat.view.Text(), w.chat.view.Entries()
	w.chat.mu.Unlock()
	if input != words {
		t.Fatalf("the input holds %q, want the typed words", input)
	}
	last := entries[len(entries)-1].Text
	if !strings.HasPrefix(last, "Not sent: ") || !strings.HasSuffix(last, "Your message is back in the input.") {
		t.Fatalf("the chat says %q", last)
	}
	for _, c := range opened() {
		for len(c.sent) > 0 {
			if got := <-c.sent; strings.Contains(got, words) {
				t.Fatalf("a message that came back was also sent: %q", got)
			}
		}
	}
}
