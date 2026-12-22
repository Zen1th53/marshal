package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// quietChat is a chat session that says nothing on its own. Tests give the
// workspace what a session reports through applyChatEvent.
type quietChat struct {
	mu      sync.Mutex
	turns   []chattransport.Turn
	answers map[string]chattransport.Decision
	count   int
	closed  bool
	// sending, when set, is closed once a message is on its way; Send then
	// returns only when the chat is closed.
	sending chan struct{}
	ended   chan struct{}
}

func newQuietChat() *quietChat {
	return &quietChat{answers: map[string]chattransport.Decision{}, ended: make(chan struct{})}
}

func (c *quietChat) Start(context.Context, chattransport.Session) error { return nil }
func (c *quietChat) Resume(context.Context, string) error               { return nil }
func (c *quietChat) SessionID() string                                  { return "synthetic-session" }
func (c *quietChat) Events() <-chan chattransport.Event                 { return nil }
func (c *quietChat) Permissions() <-chan chattransport.PermissionAsk    { return nil }

func (c *quietChat) Send(ctx context.Context, turn chattransport.Turn) error {
	c.mu.Lock()
	c.turns = append(c.turns, turn)
	sending := c.sending
	c.mu.Unlock()
	if sending == nil {
		return nil
	}
	close(sending)
	select {
	case <-c.ended:
		return errors.New("the chat was closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *quietChat) Decide(_ context.Context, ask chattransport.PermissionAsk, d chattransport.Decision) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answers[ask.ID] = d
	c.count++
	return nil
}

func (c *quietChat) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.ended)
	}
	return nil
}

func (c *quietChat) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// openQuietChat gives w an open Marshal chat of provider.
func openQuietChat(w *Workspace, provider string, args ...string) *quietChat {
	tr := newQuietChat()
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	w.chat.tr, w.chat.provider, w.chat.args, w.chat.status = tr, provider, args, "live"
	w.chat.asks = map[string]chattransport.PermissionAsk{}
	return tr
}

func chatStage(w *Workspace) vm.Chat {
	var b vm.Board
	w.collectV2Chat(&b)
	return b.Chat
}

// The Board names the state the chat's session reported, in every state.
func TestChatStageFollowsTheSession(t *testing.T) {
	w := emptyBoardWorkspace(t)
	if c := chatStage(w); c.Stage != "" || c.InputKnown {
		t.Fatalf("no chat: %+v", c)
	}
	w.chat.startFailed.Store(&chatStartFailure{errors.New("the program is not installed")})
	if c := chatStage(w); c.Stage != "failed" || !strings.Contains(c.Error, "not installed") || c.Bound {
		t.Fatalf("a chat that did not start: %+v", c)
	}
	w.chat.startFailed.Store(nil)
	openQuietChat(w, "claude")
	bound, known := w.boardChatAuthorityBound()
	if !bound || !known {
		// Without a proposal channel this edition calls the chat not bound,
		// and says only that.
		if c := chatStage(w); c.Stage != "not bound" || !c.InputClear {
			t.Fatalf("a chat with no channel: %+v", c)
		}
		return
	}
	stages := []struct {
		name  string
		event chattransport.Event
		stage string
		error string
	}{
		{"running", chattransport.Event{Kind: chattransport.EventSession, Model: "m"}, "live", ""},
		{"provider error", chattransport.Event{Kind: chattransport.EventError, Text: "the service is overloaded"}, chatProviderError, "overloaded"},
		{"the provider got over it", chattransport.Event{Kind: chattransport.EventText, MessageID: "m1", Text: "Done."}, "live", ""},
		{"ended", chattransport.Event{Kind: chattransport.EventExit, Text: "exit code 0"}, chatResumesOnMessage, ""},
		{"resumed", chattransport.Event{Kind: chattransport.EventSession, Model: "m"}, "live", ""},
		{"crashed", chattransport.Event{Kind: chattransport.EventExit, IsError: true, Text: "exit code 71"}, "failed", "71"},
	}
	for _, s := range stages {
		w.applyChatEvent(s.event)
		c := chatStage(w)
		if c.Stage != s.stage || !strings.Contains(c.Error, s.error) || s.error == "" && c.Error != "" {
			t.Fatalf("%s: %+v, want stage %q", s.name, c, s.stage)
		}
		if usable := s.stage != "failed"; c.InputClear != usable || c.InputKnown != usable {
			t.Fatalf("%s: input %+v", s.name, c)
		}
	}
	title, _ := dockStripTitle(dockStripOf(func() (b vm.Board) { w.collectV2Chat(&b); return }()), true, 200, false)
	if !strings.Contains(title, "Failed") || !strings.Contains(title, "71") {
		t.Fatalf("title: %q", title)
	}
}

// The Board's Marshal segment reads the open chat, and only that.
func TestLiveChatIsTheOpenSession(t *testing.T) {
	w := emptyBoardWorkspace(t)
	if c := w.v2LiveChat(); c.Live || w.chatInProviderPane() {
		t.Fatalf("no chat: %+v", c)
	}
	openQuietChat(w, "antigravity", "--model", "m")
	c := w.v2LiveChat()
	if !c.Live || c.Provider != canonicalNeutralProvider("antigravity") || !slices.Equal(c.Args, []string{"--model", "m"}) {
		t.Fatalf("open chat: %+v", c)
	}
}

// After a run closed, the owner's own message is the planner's turn; a notice
// of the runtime, a message from before the close and a finished turn are not.
func TestOwnerMessageAfterCloseIsPlanning(t *testing.T) {
	w := emptyBoardWorkspace(t)
	openQuietChat(w, "claude")
	closed := time.Now().Add(-time.Minute)
	in := flowIn{hasRun: true, run: marshal.Run{State: marshal.Closed}}
	in.v.board.Events = append(in.v.board.Events, events.Event{Type: events.EventTypeMarshalRunClosed, At: closed})
	say := func(at time.Time, text string) {
		w.chat.mu.Lock()
		w.chat.view.Append(chat.Entry{Role: chat.You, At: at, Text: text})
		w.chat.mu.Unlock()
	}
	want := func(name string, planning bool) {
		t.Helper()
		if got := w.ownerGoalSent(in); got != planning {
			t.Fatalf("%s: planning %v, want %v", name, got, planning)
		}
	}
	want("nothing said", false)
	say(closed.Add(-time.Second), "the earlier goal")
	w.noteNativeTurn("t1", true, "the earlier goal")
	want("a message from before the close", false)
	w.noteNativeTurn("t2", false, "a notice")
	say(time.Now(), "add a percent key")
	want("the runtime's own turn", false)
	w.noteNativeTurn("t3", true, "add a percent key")
	want("the owner's goal", true)
	say(time.Now(), "/marshal status")
	want("a command", false)
	say(time.Now(), "and a clear key")
	want("a second message", true)
	w.applyChatEvent(chattransport.Event{Kind: chattransport.EventResult})
	want("the turn ended", false)
	in.run.State = marshal.Reviewing
	w.noteNativeTurn("t4", true, "go on")
	want("an open run", false)
}

// Closing the chat for a restart while a message is on its way ends that
// message with a clear answer and starts nothing on the old session again.
func TestChatRestartDuringASend(t *testing.T) {
	w := emptyBoardWorkspace(t)
	tr := openQuietChat(w, "claude")
	tr.sending = make(chan struct{})
	watching, cancelled := make(chan struct{}), false
	m := w.marshalSession()
	m.mu.Lock()
	m.draftCancel, m.draftDone = func() { cancelled = true; close(watching) }, watching
	m.mu.Unlock()
	sent := make(chan app.ChatDelivery, 1)
	go func() { sent <- w.sendMarshalChat(t.Context(), tr, chattransport.NewTurn("hello")).State }()
	<-tr.sending
	if err := w.closeChatForRestart(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case state := <-sent:
		if state == app.ChatAccepted {
			t.Fatal("a message the closed chat never took is called accepted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the message still waits on the closed chat")
	}
	if !tr.isClosed() || w.nativeChatActive() || !cancelled {
		t.Fatalf("closed %v, open %v, watcher cancelled %v", tr.isClosed(), w.nativeChatActive(), cancelled)
	}
	if stage := chatStage(w).Stage; stage == "live" {
		t.Fatalf("a closed chat is called %q", stage)
	}
}

// The run of the open conversation is saved for the next start, and nothing
// else of the saved chat changes.
func TestChatRunBindingKeepsTheConversation(t *testing.T) {
	w := emptyBoardWorkspace(t)
	root := t.TempDir()
	if err := saveChatBinding(root, chatBinding{Provider: "claude", SessionID: "synthetic-session", RunID: "RUN-1"}); err != nil {
		t.Fatal(err)
	}
	if err := w.bindCurrentMarshalChatRun(root, "RUN-2"); err != nil {
		t.Fatal(err)
	}
	if b := loadChatBinding(root); b.RunID != "RUN-2" || b.Provider != "claude" || b.SessionID != "synthetic-session" {
		t.Fatalf("binding: %+v", b)
	}
}
