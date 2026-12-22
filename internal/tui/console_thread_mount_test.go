//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

func mountedThreadFrame(w *Workspace) string {
	lines, _, _ := w.frameLines(80, 24)
	return StripANSI(strings.Join(lines, "\n"))
}

func mountThreadChat(t *testing.T, fake *fakeChatTransport) *Workspace {
	t.Helper()
	w, runtime := realControlWorkspace(t, "SESSION-thread-mount")
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.homeBoard = true
	w.state.Marshal = &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	consoleThreadAttach(t, w, runtime.ProjectRoot(), fake)
	t.Cleanup(w.stopNativeChat)
	consoleViewCommand(t, w, t.Context(), "/view console")
	if frame := mountedThreadFrame(w); !strings.Contains(frame, "No messages in this chat yet.") || !strings.Contains(frame, "TYPE") {
		t.Fatalf("missing empty transcript or prompt:\n%s", frame)
	}
	return w
}

func TestConsoleThreadMountLaunchAndExit(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-thread-launch")
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.state.Marshal = &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	withChatHost(t, w)
	fake := newFakeChatTransport()
	probe, factory := nativeChatProbe, nativeChatTransport
	nativeChatProbe = func(context.Context, string, string) error { return nil }
	nativeChatTransport = func(string) (chattransport.Transport, error) { return fake, nil }
	t.Cleanup(func() { nativeChatProbe, nativeChatTransport = probe, factory })
	dir, err := newBriefingDir(runtime.ProjectRoot(), "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.launchNativeChat(t.Context(), "codex", runtime.ProjectRoot(), "codex", nil, nil, dir, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.stopNativeChat)
	w.chat.mu.Lock()
	d, ok := w.chat.tr.(*hostChatView)
	w.chat.mu.Unlock()
	if !ok || w.consoleThreadCurrent() == nil || w.palette.consoleStatus != nil {
		t.Fatal("launch must record the conversation of the host without opting in")
	}
	w.focusNativeChat(true)
	statusPress(t, w, "a", "\r")
	chatWaitFor(t, "pre-attachment turn", func() bool { return len(fake.sentTurns()) == 1 })
	chatWaitFor(t, "the turn in the record", func() bool { return len(consoleThreadTurns(w)) == 1 })
	id := consoleThreadTurns(w)[0]
	fake.events <- chattransport.Event{Kind: chattransport.EventTextDelta, TurnID: id, MessageID: "m", Text: "partial reply\n"}
	consoleViewCommand(t, w, t.Context(), "/view console")
	chatWaitFor(t, "stream in Console", func() bool { return strings.Contains(mountedThreadFrame(w), "partial reply") })
	for _, size := range [][2]int{{48, 30}, {80, 24}, {120, 40}} {
		lines, _, _ := w.frameLines(size[0], size[1])
		if len(lines) != size[1] || !strings.Contains(StripANSI(lines[len(lines)-1]), "TYPE") {
			t.Fatalf("lost frame or prompt at %v", size)
		}
		for _, line := range lines {
			if VisibleLen(line) > size[0] {
				t.Fatalf("row overflow at %v", size)
			}
		}
	}
	old := w.consoleMount.thread
	fake.events <- chattransport.Event{Kind: chattransport.EventExit, TurnID: id, Text: "session ended"}
	chatWaitFor(t, "interrupted turn", func() bool { return strings.Contains(mountedThreadFrame(w), "Turn interrupted") })
	consoleViewCommand(t, w, t.Context(), "/view board")
	if w.consoleMount != nil || old.workspace() != nil || !strings.Contains(mountedThreadFrame(w), "MARSHAL CHAT") {
		t.Fatal("leaving Console did not restore the native pane")
	}
	consoleViewCommand(t, w, t.Context(), "/view console")
	if !strings.Contains(mountedThreadFrame(w), "partial reply") || w.consoleMount.thread == old || w.chat.tr != d {
		t.Fatal("reattachment lost the replay or replaced the controller")
	}
}

func TestConsoleThreadMountInput(t *testing.T) {
	fake := newFakeChatTransport()
	w := mountThreadChat(t, fake)
	statusPress(t, w, "X", "?", "\t")
	if w.nativeChatFocused() || !strings.Contains(mountedThreadFrame(w), "KEYS") || w.stopAsk.Load() {
		t.Fatal("typing ran a shortcut or Tab failed to park the prompt")
	}
	statusPress(t, w, "\t", "\x0b")
	if !w.palette.IsOpen() {
		t.Fatal("Ctrl+K did not reach the palette")
	}
	statusPress(t, w, "\x1b")
	if w.palette.IsOpen() || !w.nativeChatFocused() || w.consoleThreadDraft() != "X?" {
		t.Fatal("palette dismissal changed the chat")
	}
	w.setOutput("first line\nsecond line", false)
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyF11})
	if !w.nativeChatFocused() || w.boardAnswerText() != "" || w.consoleThreadDraft() != "X?" {
		t.Fatal("F11 did not dismiss just the answer")
	}
	statusPress(t, w, "\x18")
	if !w.stopAsk.Load() || !strings.Contains(mountedThreadFrame(w), "Press Ctrl+X again") {
		t.Fatal("missing Stop confirmation")
	}
	statusPress(t, w, "\x1b")
	if w.stopAsk.Load() || w.consoleThreadDraft() != "X?" {
		t.Fatal("Stop cancellation lost the draft")
	}
	statusPress(t, w, "\x15")
	const paste = "/marshal build T404\nX? second line"
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: paste, Burst: true})
	if w.consoleThreadDraft() != paste || !strings.Contains(mountedThreadFrame(w), "second line") {
		t.Fatal("paste did not stay in the prompt")
	}
	statusPress(t, w, "\r")
	chatWaitFor(t, "literal paste", func() bool { return len(fake.sentTurns()) == 1 })
	if fake.sentTurns()[0] != paste {
		t.Fatal("multiline paste changed")
	}
	// Return the failed message on the terminal loop, as in an interactive session.
	w.uiEvents = make(chan func(), 16)
	statusPress(t, w, "b", "\r")
	chatWaitFor(t, "busy refusal", func() bool { return w.consoleMount.thread.notice().Failed })
	for len(w.uiEvents) > 0 {
		(<-w.uiEvents)()
	}
	frame := mountedThreadFrame(w)
	if w.consoleThreadDraft() != "b" || !strings.Contains(frame, "Not sent: b") || !strings.Contains(frame, "still running") || len(fake.sentTurns()) != 1 {
		t.Fatalf("missing refusal or restored draft:\n%s", frame)
	}
}

func TestConsoleThreadMountManual(t *testing.T) {
	fake := newFakeChatTransport()
	w := mountThreadChat(t, fake)
	enableManualPlanningForTest(t, w)
	if !w.nativeChatShown() {
		fake = newFakeChatTransport()
		consoleThreadAttach(t, w, w.providerRoot(), fake)
	}
	for _, step := range []string{"build T404", "review T404", "merge T404", "return T404 too slow"} {
		w.clearCommandFailure()
		w.closeBoardAnswer()
		w.focusNativeChat(true)
		cmd := "/marshal " + step
		before := w.outputSeq.Load()
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: cmd})
		statusPress(t, w, "\r")
		state := w.GetUIState()
		if state.LastCommand != cmd || w.outputSeq.Load() == before || state.LastOutput == "" || w.consoleThreadDraft() != "" {
			t.Fatalf("missing command response for %s", step)
		}
	}
	if len(fake.sentTurns()) != 0 || len(consoleThreadTurns(w)) != 0 {
		t.Fatal("Manual function reached provider")
	}
	w.clearCommandFailure()
	w.setOutput("Command answered", false)
	if frame := mountedThreadFrame(w); !strings.Contains(frame, "Command answered") || !strings.Contains(frame, "TYPE") {
		t.Fatalf("answer displaced Console:\n%s", frame)
	}
}

func TestConsoleThreadMountUnavailable(t *testing.T) {
	w, _, _ := boardWithNativeChat(t)
	consoleViewCommand(t, w, t.Context(), "/view console")
	w.focusNativeChat(true)
	statusPress(t, w, "x")
	frame := mountedThreadFrame(w)
	if !strings.Contains(frame, "MARSHAL CHAT") || strings.Contains(frame, "Transcript unavailable") || w.consoleThreadDraft() != "x" {
		t.Fatal("untapped provider lost its pane or input")
	}
	w.stopNativeChat()
	if frame := mountedThreadFrame(w); strings.Contains(frame, "Transcript unavailable") || !strings.Contains(frame, "TYPE") {
		t.Fatal("no structured chat should leave Console Home intact")
	}
}

func TestConsoleThreadMountKnownSecrets(t *testing.T) {
	for _, pad := range []int{0, 4092} {
		fake := newFakeChatTransport()
		w := mountThreadChat(t, fake)
		c := w.consoleMount.thread
		id := consoleThreadSay(t, c, "show the result")
		fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: id, MessageID: "first", Text: strings.Repeat("x", pad) + "cobalt-"}
		fake.events <- chattransport.Event{Kind: chattransport.EventToolUse, TurnID: id, ToolID: "t", ToolName: "Read"}
		fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: id, MessageID: "second", Text: "lilac after"}
		fake.events <- chattransport.Event{Kind: chattransport.EventResult, TurnID: id}
		consoleThreadWait(t, c, "completed replay", 80, 100, func(s string) bool {
			return strings.Contains(s, "lilac after") && !strings.Contains(s, "Turn running")
		})
		w.mu.Lock()
		w.state.KnownSecrets = []string{"cobalt-lilac"}
		w.mu.Unlock()
		for _, text := range []string{consoleThreadText(c, 80, 100), mountedThreadFrame(w)} {
			if strings.Contains(text, "coba") || strings.Contains(text, "lilac") || !strings.Contains(text, "after") || (pad > 0 && !strings.Contains(text, "Transcript truncated")) {
				t.Fatalf("split value was exposed or safe context lost at offset %d", pad)
			}
		}
	}
}
