package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// withChatHost gives the window a Marshal host in its own process. Without one a
// window has no Marshal chat.
func withChatHost(t *testing.T, w *Workspace) {
	t.Helper()
	if w.runtime == nil || w.executionHost != nil {
		return
	}
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	w.AttachExecutionHost(host)
}

// hostedFake opens the conversation in the window's host with a fake provider.
func hostedFake(t *testing.T, w *Workspace) *fakeChatTransport {
	t.Helper()
	fake := newFakeChatTransport()
	standInProvider(t, func(string) (chattransport.Transport, error) { return fake, nil })
	history := nativeChatHistoryDir
	empty := t.TempDir()
	nativeChatHistoryDir = func(string) (string, error) { return empty, nil }
	t.Cleanup(func() {
		w.stopNativeChat()
		nativeChatHistoryDir = history
	})
	return fake
}

func launchHostedFake(t *testing.T, w *Workspace) error {
	t.Helper()
	dir, err := newBriefingDir(w.providerRoot(), "codex")
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.launchNativeChat(t.Context(), "codex", w.providerRoot(), "/opt/codex", marshalChatArgs(t, w, "codex"), nil, dir, nil)
	return err
}

func chatRoles(w *Workspace, text string) (roles []chat.Role) {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	for _, e := range w.chat.view.Entries() {
		if strings.Contains(e.Text, text) {
			roles = append(roles, e.Role)
		}
	}
	return roles
}

func TestWindowWithoutAHostStartsNoProvider(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-no-host", false)
	fake := hostedFake(t, w)
	err := launchHostedFake(t, w)
	if err == nil || !strings.Contains(err.Error(), "marshal serve") || fake.started || w.nativeChatActive() {
		t.Fatalf("started=%v: %v", fake.started, err)
	}
}

// Both editions: a window with a host of its own sends, asks and answers.
func TestWindowWithItsOwnHostTalksToTheMarshal(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-own-host", false)
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	fake := hostedFake(t, w)
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	if loadChatBinding(w.providerRoot()).Conversation == "" {
		t.Fatal("no attached terminal can find the conversation")
	}
	w.chat.mu.Lock()
	view := w.chat.tr
	w.chat.mu.Unlock()

	// An order waits behind a notice. It allows nothing until its own turn.
	if receipt := w.sendMarshalChat(t.Context(), view, chattransport.NewTurn("a notice")); receipt.State != app.ChatAccepted {
		t.Fatal(receipt.Err)
	}
	chatWaitFor(t, "the notice", func() bool { return len(fake.sentTurns()) == 1 })
	order := chattransport.NewTurn("do the work")
	order.Owner = true
	if receipt := w.sendMarshalChat(t.Context(), view, order); receipt.State != app.ChatAccepted {
		t.Fatal(receipt.Err)
	}
	if w.marshalTurnFromOwner() {
		t.Fatal("a waiting order gave its authority to the notice before it")
	}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult}
	chatWaitFor(t, "the order", func() bool { return len(fake.sentTurns()) == 2 })
	if !w.marshalTurnFromOwner() {
		t.Fatal("the owner's order has no authority in its own turn")
	}

	fake.perms <- chattransport.PermissionAsk{ID: "ask-1", Provider: "codex", ToolName: "Bash", Input: json.RawMessage(`{"command":"make check"}`), Summary: "make check"}
	var req permission.Request
	chatWaitFor(t, "the request", func() bool {
		w.permissions.mu.Lock()
		defer w.permissions.mu.Unlock()
		for _, r := range w.permissions.inbox {
			if r.ApprovalBinding == "ask-1" {
				req = r
				return true
			}
		}
		return false
	})
	if err := w.answerNativeChatAsk(t.Context(), req, true, "test"); err != nil {
		t.Fatal(err)
	}
	if d, ok := fake.decision("ask-1"); !ok || !d.Allow {
		t.Fatalf("the provider got %+v %v", d, ok)
	}

	// A second notice behind the order takes the authority away again.
	fake.events <- chattransport.Event{Kind: chattransport.EventResult}
	if receipt := w.sendMarshalChat(t.Context(), view, chattransport.NewTurn("another notice")); receipt.State != app.ChatAccepted {
		t.Fatal(receipt.Err)
	}
	chatWaitFor(t, "the second notice", func() bool { return len(fake.sentTurns()) == 3 })
	if w.marshalTurnFromOwner() {
		t.Fatal("a notice runs with the authority of the order before it")
	}
}

// Both editions: a turn may end the moment the chat is open. The window acts on
// it then, for example on a question that the turn left for the owner.
func TestWindowSeesATurnThatEndsAtOnce(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-ends-at-once", false)
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	fake := hostedFake(t, w)
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult, IsError: true, Text: "the limit is reached"}
	chatWaitFor(t, "the end of the turn", func() bool { return len(chatRoles(w, "the limit is reached")) == 1 })
}

// attachedHost plays the host of an attached terminal.
type attachedHost struct {
	control.Client
	hub *control.Hub

	mu        sync.Mutex
	records   []control.JournalRecord
	submitted []control.Command
	lose      int // answers that get lost
}

func (h *attachedHost) Subscribe(ctx context.Context, c control.Cursor) (control.Subscription, error) {
	return h.hub.Subscribe(ctx, c)
}

func (h *attachedHost) Snapshot(context.Context, control.Query) (control.Snapshot, error) {
	return control.Snapshot{}, errors.New("not in this test")
}

func (h *attachedHost) Submit(_ context.Context, c control.Command) (control.Receipt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.submitted = append(h.submitted, c)
	if h.lose > 0 {
		h.lose--
		return control.Receipt{}, errors.New("connection reset")
	}
	return control.Receipt{RequestID: c.RequestID, TargetID: c.TargetID, State: control.Accepted}, nil
}

func (h *attachedHost) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	read, ok := c.Operation.(control.ReadJournal)
	if !ok || c.Session != "chat-1" {
		return control.SessionReply{}, errors.New("no such conversation")
	}
	from := min(int(read.After.Seq), len(h.records))
	to := min(from+2, len(h.records)) // more than one page
	return control.SessionReply{Journal: &control.JournalPage{Records: append([]control.JournalRecord(nil), h.records[from:to]...),
		Head: uint64(len(h.records)), Next: control.JournalCursor{HostEpoch: "epoch", Seq: uint64(to)}}}, nil
}

func (h *attachedHost) add(records ...control.JournalRecord) {
	h.mu.Lock()
	for _, r := range records {
		r.Seq = uint64(len(h.records)) + 1
		h.records = append(h.records, r)
	}
	h.mu.Unlock()
	h.hub.Publish("chat-1", 0)
}

func TestAttachedTerminalSharesTheConversation(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-attached", false)
	w.screen = NewScreen(nil)
	fake := hostedFake(t, w)
	if err := saveChatBinding(w.providerRoot(), chatBinding{Provider: "codex", Conversation: "chat-1"}); err != nil {
		t.Fatal(err)
	}
	host := &attachedHost{hub: control.NewHub("epoch", 16), lose: 1}
	hours := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	host.add(control.JournalRecord{Turn: "one", State: "running", Text: "typed elsewhere", At: hours},
		control.JournalRecord{Turn: "one", Kind: "text", Message: "m1", Text: "an answer", At: hours},
		control.JournalRecord{Turn: "one", Kind: "result"})
	w.AttachExecutionClient(host)
	chatWaitFor(t, "the conversation", func() bool { return len(chatRoles(w, "an answer")) == 1 })
	if roles := chatRoles(w, "typed elsewhere"); len(roles) != 1 || roles[0] != chat.You {
		t.Fatalf("the other terminal's message is drawn as %v", roles)
	}
	w.chat.mu.Lock()
	for _, e := range w.chat.view.Entries() {
		if (e.Text == "typed elsewhere" || e.Text == "an answer") && !e.At.Equal(hours) {
			t.Errorf("%q is shown with the time %v, not %v", e.Text, e.At, hours)
		}
	}
	w.chat.mu.Unlock()
	if said := w.marshalSaid.Load(); said == nil || !said.at.Equal(hours) {
		t.Errorf("the last reply is kept as %+v", said)
	}

	w.focusNativeChat(true)
	w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "typed here"})
	w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyEnter})
	sent := func() []control.Command {
		host.mu.Lock()
		defer host.mu.Unlock()
		return append([]control.Command(nil), host.submitted...)
	}
	chatWaitFor(t, "the message", func() bool { return len(sent()) == 2 })
	if commands := sent(); commands[0] != commands[1] || commands[0].TargetID != "chat-1" {
		t.Fatalf("a lost answer was asked for with another command: %+v", commands)
	}
	id := control.Ref(sent()[0].RequestID)
	host.add(control.JournalRecord{Turn: id, State: "running", Text: "typed here"}, control.JournalRecord{Turn: id, Kind: "text", Message: "m2", Text: "second answer"})
	chatWaitFor(t, "its answer", func() bool { return len(chatRoles(w, "second answer")) == 1 })
	if n := len(chatRoles(w, "typed here")); n != 1 {
		t.Fatalf("the message is on the screen %d times", n)
	}

	if err := launchHostedFake(t, w); err == nil || fake.started {
		t.Fatalf("an attached terminal started a provider: %v", err)
	}
	if _, err := w.handleViewChat(t.Context(), []string{"new"}); err == nil || !w.nativeChatActive() {
		t.Fatalf("an attached terminal ended the conversation: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := len(sent()); n != 2 {
		t.Fatalf("%d commands were sent", n)
	}
}
