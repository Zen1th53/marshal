//go:build linux

package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// consoleThreadChat docks a structured chat the way launchNativeChat does,
// with the Console tap below the durable outbox, and focuses it.
func consoleThreadChat(t *testing.T, tr chattransport.Transport) (*consoleThread, *chattransport.Durable) {
	t.Helper()
	// The chat saves into this test's folder until the workspace has closed:
	// made before the workspace, the folder is deleted after it.
	t.TempDir()
	w, runtime := realControlWorkspace(t, "SESSION-console-thread", false)
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.state.Marshal = &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	d := consoleThreadAttach(t, w, runtime.ProjectRoot(), tr)
	t.Cleanup(w.stopNativeChat)
	c := w.newConsoleThread()
	t.Cleanup(c.dispose)
	return c, d
}

func consoleThreadAttach(t *testing.T, w *Workspace, root string, tr chattransport.Transport) *chattransport.Durable {
	t.Helper()
	d, err := chattransport.Persisted(tapConsoleThread(tr), filepath.Join(t.TempDir(), "chat-outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	w.attachNativeChat(d, root, nil, nil, nil, nil, "", false)
	w.focusNativeChat(true)
	return d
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

// consoleThreadTurns is the owner turn IDs the tap observed, oldest first.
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
	c, _ := consoleThreadChat(t, fake)
	w := c.w
	w.mu.Lock()
	w.state.KnownSecrets = []string{"hidden-value-4821"}
	w.mu.Unlock()

	if got := consoleThreadText(c, 80, 21); !strings.Contains(got, "Transcript unavailable") {
		t.Fatalf("empty chat shows %q", got)
	}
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
	if len(entries) == 0 || entries[0].Role != chat.You || entries[0].Text != "explain T-031" {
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
		c, _ := consoleThreadChat(t, fake)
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

type consoleThreadRefusingTransport struct{ *fakeChatTransport }

func (consoleThreadRefusingTransport) Send(context.Context, chattransport.Turn) error {
	return errors.New("stdin closed")
}

// A write the provider never took shows the turn as interrupted; the
// controller keeps the text in the outbox, so nothing typed is lost.
func TestConsoleThreadUndeliveredKeepsText(t *testing.T) {
	c, d := consoleThreadChat(t, consoleThreadRefusingTransport{newFakeChatTransport()})
	consoleThreadSay(t, c, "keep me")
	got := consoleThreadWait(t, c, "the undelivered turn", 80, 21, func(s string) bool { return strings.Contains(s, "Turn interrupted") })
	if !strings.Contains(got, "keep me") {
		t.Fatalf("prompt lost:\n%s", got)
	}
	if p := d.Pending(); p == nil || p.Text != "keep me" {
		t.Fatalf("outbox lost the text: %+v", p)
	}
	chatWaitFor(t, "the failure note", func() bool { return c.notice().Failed })
	// The transcript already shows this message as a turn.
	if n := c.notice(); n.Unsent != "" || !strings.Contains(n.Text, "stdin closed") {
		t.Fatalf("notice %+v", n)
	}
}

// A message sent while a turn runs is refused by the outbox and never
// becomes a turn. The controller puts it back in the chat's input; the
// notice carries the reason and the text either way.
func TestConsoleThreadRefusedWhileBusy(t *testing.T) {
	fake := newFakeChatTransport()
	c, _ := consoleThreadChat(t, fake)
	w := c.w
	turn := consoleThreadSay(t, c, "long job")
	if n := c.notice(); n != (consoleThreadNotice{}) {
		t.Fatalf("a delivered message has the notice %+v", n)
	}
	w.composer.SetText("another draft")
	consoleThreadType(t, c, "also this")
	c.key(t.Context(), KeyEvent{Type: KeyEnter})
	chatWaitFor(t, "the refusal", func() bool { return c.notice().Failed })
	if n := c.notice(); n.Unsent != "also this" || !strings.Contains(n.Text, "still running") {
		t.Fatalf("notice %+v", n)
	}
	if got := w.consoleThreadDraft(); got != "also this" {
		t.Fatalf("the refused text did not return to the prompt: %q", got)
	}
	if got := w.composer.Text(); got != "another draft" {
		t.Fatalf("the Board draft became %q", got)
	}
	if n := len(fake.sentTurns()); n != 1 {
		t.Fatalf("%d turns reached the provider", n)
	}
	// The running turn goes on, whole.
	fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: turn, MessageID: "m1", Text: "long answer"}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult, TurnID: turn}
	got := consoleThreadWait(t, c, "the running turn's end", 80, 21, func(s string) bool {
		return strings.Contains(s, "long answer") && !strings.Contains(s, "Turn running")
	})
	if strings.Contains(got, "also this") || strings.Contains(got, "Transcript gap") {
		t.Fatalf("the refused message entered the transcript:\n%s", got)
	}
	w.chatNote(chat.Note, "a later note")
	if n := c.notice(); n.Unsent != "also this" || n.Text != "a later note" {
		t.Fatalf("the unsent text was forgotten: %+v", n)
	}
	// What stands below its turn is not told a second time.
	w.chat.mu.Lock()
	w.chat.view.Append(chat.Entry{Role: chat.Note, Text: "You added: more", Kept: true})
	w.chat.mu.Unlock()
	if n := c.notice(); n.Text != "a later note" {
		t.Fatalf("a kept note is told again: %+v", n)
	}
	// Running a command does not lose it either.
	w.focusNativeChat(true)
	c.key(t.Context(), KeyEvent{Type: KeyCtrlU})
	consoleThreadType(t, c, "/marshal status")
	c.key(t.Context(), KeyEvent{Type: KeyEnter})
	if n := c.notice(); n.Unsent != "also this" {
		t.Fatalf("a command dropped the unsent text: %+v", n)
	}
	// Nor does a Manual step said in words, which gets its answer in the chat.
	w.chat.mu.Lock()
	w.chat.view.Append(chat.Entry{Role: chat.You, Text: "build T1"})
	w.chat.view.Append(chat.Entry{Role: chat.Note, Text: "T1 is being built."})
	w.chat.mu.Unlock()
	if n := c.notice(); n.Unsent != "also this" || n.Failed {
		t.Fatalf("a step said in words dropped the unsent text: %+v", n)
	}
	w.focusNativeChat(true)
	consoleThreadSay(t, c, "also this")
	if n := c.notice(); n != (consoleThreadNotice{}) {
		t.Fatalf("notice after the resend %+v", n)
	}
}

// Scroll keys move the transcript and never touch the draft; every other
// key stays the controller's. Keys the controller passes on still reach the
// Board's Stop confirmation. Sending returns to the latest row.
func TestConsoleThreadKeysKeepTheController(t *testing.T) {
	fake := newFakeChatTransport()
	c, _ := consoleThreadChat(t, fake)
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
	c, _ := consoleThreadChat(t, newFakeChatTransport())
	w := c.w
	enableManualPlanningForTest(t, w)
	// A mode switch may close the chat; Manual starts its own.
	fake := newFakeChatTransport()
	consoleThreadAttach(t, w, w.providerRoot(), fake)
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

// The replay belongs to the conversation: leaving the Console and
// reattaching the same transport shows it again. A new launch replaces it,
// and a chat without the tap or a disposed Console has no transcript.
func TestConsoleThreadReattachReplaceDispose(t *testing.T) {
	c, d := consoleThreadChat(t, newFakeChatTransport())
	w, root := c.w, c.w.providerRoot()
	consoleThreadSay(t, c, "old launch")
	c.dispose()
	c.dispose()
	if c.view(80, 21) != nil || c.key(t.Context(), KeyEvent{Type: KeyUp}) || c.notice() != (consoleThreadNotice{}) {
		t.Fatal("a disposed Console still reads the chat")
	}
	c.toggleTools()

	other, _ := realControlWorkspace(t, "SESSION-console-reattach", false)
	other.screen = NewScreen(nil)
	other.attachNativeChat(d, root, nil, nil, nil, nil, "", false)
	t.Cleanup(other.stopNativeChat)
	again := other.newConsoleThread()
	if got := consoleThreadText(again, 80, 21); !strings.Contains(got, "old launch") || !strings.Contains(got, "Turn running") {
		t.Fatalf("reattached Console lost the replay:\n%s", got)
	}

	c = w.newConsoleThread()
	consoleThreadText(c, 80, 21)
	c.key(t.Context(), KeyEvent{Type: KeyUp})
	c.toggleTools()
	consoleThreadAttach(t, w, root, newFakeChatTransport())
	if got := consoleThreadText(c, 80, 21); strings.Contains(got, "old launch") || !strings.Contains(got, "Transcript unavailable") {
		t.Fatalf("replacement shows stale data:\n%s", got)
	}
	if c.scroll != (console.ThreadScroll{}) || c.expand {
		t.Fatal("replacement kept the old client state")
	}
	w.attachNativeChat(newFakeChatTransport(), root, nil, nil, nil, nil, "", false)
	if got := consoleThreadText(c, 80, 21); !strings.Contains(got, "Transcript unavailable") {
		t.Fatalf("untapped chat shows %q", got)
	}
}

// One record the projection cannot use hides the rest of its turn, and the
// next owner turn starts a clean replay.
func TestConsoleThreadRecoversAfterGap(t *testing.T) {
	fake := newFakeChatTransport()
	c, _ := consoleThreadChat(t, fake)
	turn := consoleThreadSay(t, c, "many tools")
	for i := range 70 {
		id := fmt.Sprintf("tool-%d", i)
		fake.events <- chattransport.Event{Kind: chattransport.EventToolUse, TurnID: turn, ToolID: id, ToolName: "Read"} // still open
	}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult, TurnID: turn}
	consoleThreadWait(t, c, "the gap", 80, 21, func(s string) bool { return strings.Contains(s, "Transcript gap") })
	log := c.w.consoleThreadCurrent()
	chatWaitFor(t, "the turn's end", func() bool {
		log.mu.Lock()
		defer log.mu.Unlock()
		return log.running == ""
	})
	next := consoleThreadSay(t, c, "after the gap")
	fake.events <- chattransport.Event{Kind: chattransport.EventText, TurnID: next, MessageID: "m", Text: "visible again"}
	got := consoleThreadWait(t, c, "the next turn", 80, 21, func(s string) bool { return strings.Contains(s, "visible again") })
	if strings.Contains(got, "Transcript gap") || !strings.Contains(got, "Transcript truncated") {
		t.Fatalf("no clean replay after the gap:\n%s", got)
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

// The recorder alone: a replay past its bound restarts at the next owner
// turn and reports the older turns as truncated; one endless turn stops
// recording instead of growing.
func TestConsoleThreadLogBound(t *testing.T) {
	l := newConsoleThreadLog()
	l.ownerTurn(chattransport.Turn{ID: "a", Text: "first", Owner: true})
	delta := chattransport.Event{Kind: chattransport.EventTextDelta, TurnID: "a", MessageID: "m", Text: "x"}
	early := l.snapshot()
	for i := range 600 {
		delta.Text = "word "
		l.event(delta)
		if i == 0 {
			early = l.snapshot()
		}
	}
	// Fragments are gathered without changing the text or an older snapshot.
	got := vm.ProjectThread(l.snapshot().records)
	if len(l.records) > 5 || got.Resync || len(got.Turns[0].Blocks) != 1 || strings.Count(got.Turns[0].Blocks[0].Text, "word") != 600 {
		t.Fatalf("%d records, projected %+v", len(l.records), got)
	}
	if text := early.records[1].Event.Text; text != "word " {
		t.Fatalf("an older snapshot changed to %q", text)
	}
	for i := range 3 * consoleThreadRecords {
		delta.MessageID = fmt.Sprintf("m%d", i%2)
		l.event(delta)
	}
	if n := len(l.records); n != 2*consoleThreadRecords+1 {
		t.Fatalf("%d records kept", n)
	}
	if got = vm.ProjectThread(l.records); !got.Resync || len(got.Turns) != 1 {
		t.Fatalf("an overfull replay is not reported: %+v", got)
	}
	l.event(chattransport.Event{Kind: chattransport.EventResult, TurnID: "a"})
	first := l.session
	l.ownerTurn(chattransport.Turn{ID: "b", Text: "second", Owner: true})
	s := l.snapshot()
	if l.session == first || !s.truncated || len(s.records) != 1 || s.records[0].Seq != 1 {
		t.Fatalf("no clean restart: %s %v %d", l.session, s.truncated, len(s.records))
	}
	if l.ownerTurn(chattransport.Turn{ID: "b", Text: "second", Owner: true}) {
		t.Fatal("a retried delivery was recorded twice")
	}
	if l.ownerTurn(chattransport.Turn{ID: "c", Text: "notice"}) {
		t.Fatal("a runtime turn was recorded as the owner's")
	}
}
