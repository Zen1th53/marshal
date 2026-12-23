//go:build linux

package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// consoleThreadChat opens a chat with tr as its provider and focuses it.
func consoleThreadChat(t *testing.T, tr chattransport.Transport) *consoleThread {
	t.Helper()
	// The chat saves into this test's folder until the workspace has closed:
	// made before the workspace, the folder is deleted after it.
	t.TempDir()
	w, _ := realControlWorkspace(t, "SESSION-console-thread", false)
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.state.Marshal = &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	consoleThreadAttach(t, w, tr)
	c := w.newConsoleThread()
	t.Cleanup(c.dispose)
	return c
}

// consoleThreadAttach opens a new conversation of the host with tr as its
// provider, in place of the one before.
func consoleThreadAttach(t *testing.T, w *Workspace, tr chattransport.Transport) {
	t.Helper()
	withChatHost(t, w)
	w.stopNativeChat()
	if err := forgetChatConversation(w.providerRoot()); err != nil {
		t.Fatal(err)
	}
	standInProvider(t, func(string) (chattransport.Transport, error) { return tr, nil })
	t.Cleanup(w.stopNativeChat)
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	w.focusNativeChat(true)
}

func consoleThreadText(c *consoleThread, cols, rows int) string {
	return StripANSI(strings.Join(c.view(cols, rows), "\n"))
}

func consoleThreadType(t *testing.T, c *consoleThread, text string) {
	t.Helper()
	for _, r := range text {
		if !c.key(t.Context(), KeyEvent{Type: KeyRune, Rune: r}) {
			t.Fatalf("typing %q was not taken by the chat", r)
		}
	}
}

// consoleThreadSay types a message, sends it and returns the ID of the
// owner turn that reached the provider.
func consoleThreadSay(t *testing.T, c *consoleThread, text string) string {
	t.Helper()
	last := func() string {
		if turns := consoleThreadTurns(c.w); len(turns) > 0 {
			return turns[len(turns)-1]
		}
		return ""
	}
	before := last()
	consoleThreadType(t, c, text)
	if !c.key(t.Context(), KeyEvent{Type: KeyEnter}) {
		t.Fatal("Enter was not taken by the chat")
	}
	chatWaitFor(t, "the turn "+text, func() bool { return last() != before })
	return last()
}

// consoleThreadTurns is the owner turn IDs in the record, oldest first.
func consoleThreadTurns(w *Workspace) []string {
	log := w.consoleThreadCurrent()
	if log == nil {
		return nil
	}
	var ids []string
	for _, r := range log.snapshot().records {
		if r.Turn.Owner && r.State == vm.ThreadRunning {
			ids = append(ids, r.Turn.ID)
		}
	}
	return ids
}

func consoleThreadWait(t *testing.T, c *consoleThread, what string, cols, rows int, cond func(string) bool) string {
	t.Helper()
	var got string
	chatWaitFor(t, what, func() bool {
		got = consoleThreadText(c, cols, rows)
		return cond(got)
	})
	return got
}

func consoleThreadSize(t *testing.T, c *consoleThread, cols, rows int) {
	t.Helper()
	lines := c.view(cols, rows)
	if len(lines) != rows {
		t.Fatalf("%d rows for %dx%d", len(lines), cols, rows)
	}
	for _, l := range lines {
		if VisibleLen(l) != cols {
			t.Fatalf("row of %d cells at %d columns: %q", VisibleLen(l), cols, StripANSI(l))
		}
	}
}

// An owner message typed in the Console goes through the existing chat
// controller, and the transcript follows the provider's real events:
// streaming, a tool, the final reply and the turn's end.
func TestConsoleThreadFollowsTheRealChat(t *testing.T) {
	fake := newFakeChatTransport()
	c := consoleThreadChat(t, fake)
	w := c.w
	w.mu.Lock()
	w.state.KnownSecrets = []string{"hidden-value-4821"}
	w.mu.Unlock()

	consoleThreadWait(t, c, "the empty chat", 80, 21, func(s string) bool { return strings.Contains(s, "Transcript unavailable") })
	turn := consoleThreadSay(t, c, "explain T-031")
	consoleThreadWait(t, c, "the running prompt", 80, 21, func(s string) bool {
		return strings.Contains(s, "explain T-031") && strings.Contains(s, "Turn running")
	})

	// A turn Marshal sent itself is not the owner's: its output stays out
	// and does not break the replay.
	fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: "runtime-notice", MessageID: "n1", Text: "Runtime notice text"}
	fake.events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: "sess-console", Model: "claude"}
	fake.events <- chattransport.Event{Kind: chattransport.EventTextDelta, TurnID: turn, MessageID: "m1", Text: "Reading the "}
	consoleThreadWait(t, c, "streaming text", 80, 21, func(s string) bool { return strings.Contains(s, "Reading the") })
	fake.events <- chattransport.Event{Kind: chattransport.EventToolUse, TurnID: turn, MessageID: "m1", ToolID: "tool-1", ToolName: "Read"}
	fake.events <- chattransport.Event{Kind: chattransport.EventToolResult, TurnID: turn, ToolID: "tool-1"}
	fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: turn, MessageID: "m1",
		Text: "Reading the task. The key hidden-value-4821 stays out."}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult, TurnID: turn, SessionID: "sess-console"}
	got := consoleThreadWait(t, c, "the completed turn", 80, 21, func(s string) bool {
		return strings.Contains(s, "stays out") && !strings.Contains(s, "Turn running")
	})
	for _, leak := range []string{"hidden-value-4821", turn, "Runtime notice text", "sess-console"} {
		if strings.Contains(got, leak) {
			t.Fatalf("transcript shows %q:\n%s", leak, got)
		}
	}
	if !strings.Contains(got, "Read") || strings.Contains(got, "Transcript gap") {
		t.Fatalf("tool row or replay lost:\n%s", got)
	}
	// The controller's own widget still has the same conversation.
	w.chat.mu.Lock()
	entries := w.chat.view.Entries()
	w.chat.mu.Unlock()
	if !slices.ContainsFunc(entries, func(e chat.Entry) bool { return e.Role == chat.You && e.Text == "explain T-031" }) {
		t.Fatalf("controller transcript changed: %+v", entries)
	}

	// Tool details open and close for every tool.
	closed := consoleThreadText(c, 80, 21)
	c.toggleTools()
	if opened := consoleThreadText(c, 80, 21); opened == closed {
		t.Fatal("tool expansion changed nothing")
	}
	c.toggleTools()
	if again := consoleThreadText(c, 80, 21); again != closed {
		t.Fatalf("closing tools did not restore the rows:\n%s\n---\n%s", closed, again)
	}

	// Narrow, wide, light and ASCII keep exact dimensions.
	for _, size := range [][2]int{{48, 27}, {80, 21}, {120, 37}} {
		consoleThreadSize(t, c, size[0], size[1])
	}
	w.mu.Lock()
	w.theme = NewTheme(ThemeLight, false, false)
	w.mu.Unlock()
	consoleThreadSize(t, c, 48, 27)
	if s := consoleThreadText(c, 48, 27); strings.Contains(s, "…") || strings.Contains(s, "↓") {
		t.Fatalf("ASCII theme painted Unicode chrome:\n%s", s)
	}
}

// A provider exit in the middle of a reply interrupts the turn, whether or
// not the exit names it; output after a turn's end is not attached to it.
func TestConsoleThreadInterruptedAndLateOutput(t *testing.T) {
	for _, named := range []bool{true, false} {
		fake := newFakeChatTransport()
		c := consoleThreadChat(t, fake)
		first := consoleThreadSay(t, c, "first")
		fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: first, MessageID: "a", Text: "done first"}
		fake.events <- chattransport.Event{Kind: chattransport.EventResult, TurnID: first}
		fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: first, MessageID: "late", Text: "late output"}
		consoleThreadWait(t, c, "the first end", 80, 21, func(s string) bool {
			return strings.Contains(s, "done first") && !strings.Contains(s, "Turn running")
		})
		second := consoleThreadSay(t, c, "second")
		fake.events <- chattransport.Event{Kind: chattransport.EventTextDelta, TurnID: second, MessageID: "b", Text: "half a rep"}
		exit := chattransport.Event{Kind: chattransport.EventExit, Text: "provider exited", IsError: true}
		if named {
			exit.TurnID = second
		}
		fake.events <- exit
		got := consoleThreadWait(t, c, "the interruption", 80, 21, func(s string) bool { return strings.Contains(s, "Turn interrupted") })
		if strings.Contains(got, "late output") || strings.Contains(got, "Transcript gap") || !strings.Contains(got, "half a rep") {
			t.Fatalf("named=%v: late output, a gap or a lost reply:\n%s", named, got)
		}
	}
}

// A note that stands below its own turn is not told a second time in the line
// for news.
func TestConsoleThreadKeptNoteIsToldOnce(t *testing.T) {
	c := consoleThreadChat(t, newFakeChatTransport())
	w := c.w
	w.chatNote(chat.Note, "a later note")
	w.chat.mu.Lock()
	w.chat.view.Append(chat.Entry{Role: chat.Note, Text: "You added: more", Kept: true})
	w.chat.mu.Unlock()
	if n := c.notice(); n.Text != "a later note" {
		t.Fatalf("a kept note is told again: %+v", n)
	}
}

// Scroll keys move the transcript and never touch the draft; every other
// key stays the controller's. Keys the controller passes on still reach the
// Board's Stop confirmation. Sending returns to the latest row.
func TestConsoleThreadKeysKeepTheController(t *testing.T) {
	fake := newFakeChatTransport()
	c := consoleThreadChat(t, fake)
	w := c.w
	turn := consoleThreadSay(t, c, "fill")
	var long []string
	for i := range 40 {
		long = append(long, "line "+string(rune('A'+i%26)))
	}
	fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: turn, MessageID: "m", Text: strings.Join(long, "\n")}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult, TurnID: turn}
	tail := consoleThreadWait(t, c, "the long reply", 60, 10, func(s string) bool { return !strings.Contains(s, "Turn running") && strings.Contains(s, "line N") })

	c.key(t.Context(), KeyEvent{Type: KeyPaste, Paste: "draft"})
	consoleThreadType(t, c, " X?")
	for _, k := range []KeyEvent{{Type: KeyPgUp}, {Type: KeyUp}, {Type: KeyMouse, MouseButton: 64}} {
		if !c.key(t.Context(), k) {
			t.Fatalf("scroll key %v not taken", k.Type)
		}
	}
	scrolled := consoleThreadText(c, 60, 10)
	if scrolled == tail {
		t.Fatal("transcript did not scroll")
	}
	// End with a draft moves the caret, not the transcript.
	c.key(t.Context(), KeyEvent{Type: KeyEnd})
	if consoleThreadText(c, 60, 10) != scrolled {
		t.Fatal("End with a draft moved the transcript")
	}
	// Ctrl+X passes on, and one press only asks.
	if c.key(t.Context(), KeyEvent{Type: KeyCtrlX}) {
		t.Fatal("Ctrl+X was taken by the Console chat")
	}
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyCtrlX})
	if !w.stopAsk.Load() {
		t.Fatal("Ctrl+X did not ask before stopping")
	}
	if got := w.consoleThreadDraft(); got != "draft X?" {
		t.Fatalf("the draft became %q", got)
	}
	c.key(t.Context(), KeyEvent{Type: KeyCtrlU})
	c.key(t.Context(), KeyEvent{Type: KeyEnd})
	if consoleThreadText(c, 60, 10) != tail {
		t.Fatal("End on an empty draft did not return to the latest")
	}
	c.key(t.Context(), KeyEvent{Type: KeyPgUp})
	consoleThreadSay(t, c, "next question")
	if got := consoleThreadText(c, 60, 10); !strings.Contains(got, "next question") {
		t.Fatalf("sending did not return to the latest:\n%s", got)
	}
}

// In Manual the four functions are typed commands: the controller's command
// path runs each and answers, and none reaches the provider as a turn.
func TestConsoleThreadManualFunctions(t *testing.T) {
	c := consoleThreadChat(t, newFakeChatTransport())
	w := c.w
	enableManualPlanningForTest(t, w)
	// A mode switch may close the chat; Manual starts its own.
	fake := newFakeChatTransport()
	consoleThreadAttach(t, w, fake)
	for _, cmd := range []string{"/marshal build T404", "/marshal review T404", "/marshal merge T404", "/marshal return T404 too slow"} {
		w.focusNativeChat(true)
		before := w.outputSeq.Load()
		consoleThreadType(t, c, cmd)
		c.key(t.Context(), KeyEvent{Type: KeyEnter})
		if got := w.consoleThreadDraft(); got != "" {
			t.Fatalf("%s left the draft %q", cmd, got)
		}
		chatWaitFor(t, "the answer to "+cmd, func() bool { return w.outputSeq.Load() != before })
		if n := c.notice(); n.Unsent != "" {
			t.Fatalf("%s is shown as an unsent message: %+v", cmd, n)
		}
	}
	if n := len(fake.sentTurns()) + len(consoleThreadTurns(w)); n != 0 {
		t.Fatalf("commands became %d chat turns", n)
	}
}

// The replay belongs to the conversation: leaving the Console and coming back
// shows it again. Another conversation replaces it, and a chat that the host does
// not keep or a disposed Console has no transcript.
func TestConsoleThreadReattachReplaceDispose(t *testing.T) {
	c := consoleThreadChat(t, newFakeChatTransport())
	w, root := c.w, c.w.providerRoot()
	consoleThreadSay(t, c, "old launch")
	c.dispose()
	c.dispose()
	if c.view(80, 21) != nil || c.key(t.Context(), KeyEvent{Type: KeyUp}) || c.notice() != (consoleThreadNotice{}) {
		t.Fatal("a disposed Console still reads the chat")
	}
	c.toggleTools()

	c = w.newConsoleThread()
	if got := consoleThreadText(c, 80, 21); !strings.Contains(got, "old launch") || !strings.Contains(got, "Turn running") {
		t.Fatalf("the reopened Console lost the replay:\n%s", got)
	}
	c.key(t.Context(), KeyEvent{Type: KeyUp})
	c.toggleTools()
	consoleThreadAttach(t, w, newFakeChatTransport())
	if got := consoleThreadText(c, 80, 21); strings.Contains(got, "old launch") {
		t.Fatalf("replacement shows stale data:\n%s", got)
	}
	consoleThreadWait(t, c, "the empty replacement", 80, 21, func(s string) bool { return strings.Contains(s, "Transcript unavailable") })
	if c.scroll != (console.ThreadScroll{}) || c.expand {
		t.Fatal("replacement kept the old client state")
	}
	w.attachNativeChat(newFakeChatTransport(), root, nil, nil, nil, nil, "", false)
	if got := consoleThreadText(c, 80, 21); !strings.Contains(got, "Transcript unavailable") {
		t.Fatalf("a chat without the host shows %q", got)
	}
}

// A launched conversation is recorded for the Console.
func TestConsoleThreadThroughTheRealLaunch(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-console-launch", false)
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	fake := newFakeChatTransport()
	standInProvider(t, func(string) (chattransport.Transport, error) { return fake, nil })
	dir, err := newBriefingDir(runtime.ProjectRoot(), "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.launchNativeChat(t.Context(), "codex", runtime.ProjectRoot(), "/opt/codex", marshalChatArgs(t, w, "codex"), nil, dir, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.stopNativeChat)
	w.focusNativeChat(true)
	c := w.newConsoleThread()
	turn := consoleThreadSay(t, c, "hello")
	fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: turn, MessageID: "m", Text: "hi there"}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult, TurnID: turn}
	consoleThreadWait(t, c, "the reply", 80, 21, func(s string) bool {
		return strings.Contains(s, "hello") && strings.Contains(s, "hi there") && !strings.Contains(s, "Turn running")
	})
	w.stopNativeChat()
	if got := consoleThreadText(c, 80, 21); !strings.Contains(got, "Transcript unavailable") {
		t.Fatalf("a stopped chat still shows %q", got)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !fake.closed {
		t.Fatal("the provider outlived the chat")
	}
}
