//go:build linux

package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// stoppingTransport holds a message until Marshal stops.
type stoppingTransport struct {
	*fakeChatTransport
	entered chan string
}

func (s *stoppingTransport) Send(ctx context.Context, turn chattransport.Turn) error {
	_ = s.fakeChatTransport.Send(ctx, turn)
	s.entered <- turn.Text
	<-ctx.Done()
	return ctx.Err()
}

// Marshal stops while the note with a waiting answer is under way. Nobody knows
// whether it arrived, so the next start does not send it again.
func TestAnswerUnderWayWhenMarshalStopsIsNotSentAgain(t *testing.T) {
	w, runtime := sayingChat(t, newFakeChatTransport())
	if err := tellMarshal(t.Context(), w, "earlier"); err != nil {
		t.Fatal(err)
	}
	w.openAsk(portableAskProposal(t, "What now?", `[{"key":"enter","label":"go on"},{"key":"s","label":"stop"}]`))
	id := w.currentAsk().ID
	saved := w.chatBinding.beginModeWrite()
	w.answerAsk(0)
	stopping := &stoppingTransport{newFakeChatTransport(), make(chan string, 4)}
	w.attachNativeChat(stopping, w.providerRoot(), nil, nil, nil, nil, "", false, "codex")
	saved()
	select {
	case <-stopping.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the note was not sent")
	}
	closed := make(chan struct{})
	go func() { w.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(20 * time.Second):
		t.Fatal("Marshal does not stop while the note is under way")
	}

	next := NewWorkspace(runtime.Store(), w.projectID, "SESSION-after-stop")
	next.workDir = runtime.ProjectRoot()
	defer next.Close()
	again := newFakeChatTransport()
	next.attachNativeChat(again, runtime.ProjectRoot(), nil, nil, nil, nil, "", false, "codex")
	next.recoverOpenAsk()
	time.Sleep(3 * sayPoll) // nothing may come, so there is no state to wait for
	if got := again.sentTurns(); len(got) != 0 {
		t.Fatalf("sent again: %q", got)
	}
	if got := stopping.sentTurns(); len(got) != 1 {
		t.Fatalf("sent %d times: %q", len(got), got)
	}
	if rec, ok := next.loadAskRecordFromStore(id); !ok || rec.RequestReceipt.IsQueued() {
		t.Fatalf("it still waits to be sent: %+v", rec)
	}
}

// An answer waits, a second window opens and the host is killed. The next
// Marshal gets the answer once, and the one after it nothing.
func TestWaitingAnswerWithASecondWindowSurvivesAKilledHost(t *testing.T) {
	tr := &stuckTransport{fakeChatTransport: newFakeChatTransport(), entered: make(chan string, 4), release: make(chan struct{})}
	host, runtime := sayingChat(t, tr)
	t.Cleanup(func() { close(tr.release) })
	go func() { _ = tellMarshal(context.Background(), host, "earlier") }()
	<-tr.entered
	host.openAsk(portableAskProposal(t, "What now?", `[{"key":"enter","label":"go on"},{"key":"s","label":"stop"}]`))
	host.answerAsk(0)

	root := runtime.ProjectRoot()
	if err := saveChatBinding(root, chatBinding{Provider: "codex", Conversation: "chat-1"}); err != nil {
		t.Fatal(err)
	}
	window := NewWorkspace(runtime.Store(), host.projectID, "SESSION-second-window")
	window.workDir = root
	window.AttachRuntime(runtime, host.projectIdentity)
	t.Cleanup(window.Close)
	window.AttachExecutionClient(&restartingHost{hub: control.NewHub("one", 32), epoch: "one"})
	chatWaitFor(t, "the window to draw the conversation", func() bool { return window.chatNow() != nil })

	// The killed host does nothing more: its transport stays stuck.
	start := func(session string) (*Workspace, *fakeChatTransport) {
		next := NewWorkspace(runtime.Store(), host.projectID, session)
		next.workDir = root
		t.Cleanup(next.Close)
		chat := newFakeChatTransport()
		next.attachNativeChat(chat, root, nil, nil, nil, nil, "", false, "codex")
		next.recoverOpenAsk()
		return next, chat
	}
	next, chat := start("SESSION-next")
	chatWaitFor(t, "the answer at the next Marshal", func() bool { return turnsWith(chat, `answered "go on"`) == 1 && next.currentAsk() == nil })
	_, later := start("SESSION-later")
	time.Sleep(3 * sayPoll)
	if got := chat.sentTurns(); len(got) != 1 {
		t.Errorf("the next Marshal got %q", got)
	}
	if got := later.sentTurns(); len(got) != 0 {
		t.Errorf("a further start sent %q", got)
	}
}
