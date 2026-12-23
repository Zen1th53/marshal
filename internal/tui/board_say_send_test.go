//go:build linux

package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// stuckTransport is a provider at the moment Marshal dies: Send never
// returns, before or after the message was written.
type stuckTransport struct {
	*fakeChatTransport
	written bool
	entered chan string
	release chan struct{}
}

func (s *stuckTransport) Send(ctx context.Context, turn chattransport.Turn) error {
	if s.written {
		_ = s.fakeChatTransport.Send(ctx, turn)
	}
	s.entered <- turn.Text
	<-s.release
	return errors.New("the process is gone")
}

type failingTransport struct {
	*fakeChatTransport
	err error
}

func (f *failingTransport) Send(ctx context.Context, turn chattransport.Turn) error {
	_ = f.fakeChatTransport.Send(ctx, turn)
	return f.err
}

// attachDurable opens the chat of root over tr, with the saved outbox.
func attachDurable(t *testing.T, w *Workspace, root string, tr chattransport.Transport) *chattransport.Durable {
	t.Helper()
	d, err := chattransport.Persisted(tr, statepath.Path(root, "chat-outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.attachNativeChat(d, root, nil, nil, nil, nil, "", false, "codex")
	w.notePendingNativeChat(d)
	return d
}

func durableChat(t *testing.T, tr chattransport.Transport) (*Workspace, *app.Runtime) {
	t.Helper()
	w, runtime := realControlWorkspace(t, "SESSION-say-send", false)
	w.screen = NewScreen(nil)
	attachDurable(t, w, runtime.ProjectRoot(), tr)
	t.Cleanup(w.stopNativeChat)
	return w, runtime
}

func endTurn(w *Workspace, tr *fakeChatTransport) {
	w.chat.mu.Lock()
	id := w.chat.turnID
	w.chat.mu.Unlock()
	tr.events <- chattransport.Event{Kind: chattransport.EventResult, TurnID: id}
}

// Every sender, stopped by a crash while its message waits, before it is
// written and after it is written: the next start never sends it again, and
// the owner can still read what was not confirmed. Only an answer that still
// waited was certainly not sent: the next Marshal gets it once, with its
// question.
func TestBoardMessagesSurviveACrashOnce(t *testing.T) {
	const text = "keep the current goal"
	senders := map[string]struct {
		owner bool
		send  func(t *testing.T, w *Workspace)
	}{
		"owner's words": {true, func(t *testing.T, w *Workspace) { w.sayToMarshal(t.Context(), text) }},
		"notice":        {false, func(t *testing.T, w *Workspace) { w.sayAs(t.Context(), text, true) }},
		"request notice": {false, func(t *testing.T, w *Workspace) {
			w.sayTurn(t.Context(), chattransport.NewTurn(text), t.Context())
		}},
		"answer": {false, func(t *testing.T, w *Workspace) {
			w.openAsk(portableAskProposal(t, "What now?", `[{"key":"enter","label":"`+text+`"},{"key":"s","label":"stop"}]`))
			go w.answerAsk(0)
		}},
	}
	for name, sender := range senders {
		for _, stage := range []string{"waiting", "before the write", "after the write"} {
			t.Run(name+"/"+stage, func(t *testing.T) {
				tr := &stuckTransport{fakeChatTransport: newFakeChatTransport(), written: stage == "after the write", entered: make(chan string, 4), release: make(chan struct{})}
				w, runtime := durableChat(t, tr)
				t.Cleanup(func() { close(tr.release) })
				root := runtime.ProjectRoot()
				if stage == "waiting" {
					go func() { _ = w.deliverNativeChatTurn(context.Background(), "earlier") }()
					<-tr.entered
				}
				sender.send(t, w)
				if stage == "waiting" {
					chatWaitFor(t, "the message to be taken", func() bool {
						if card := w.currentAsk(); card != nil {
							return card.answerPending()
						}
						w.say.mu.Lock()
						defer w.say.mu.Unlock()
						return len(w.say.pending) == 1
					})
				} else if got := <-tr.entered; got != text {
					t.Fatalf("sent %q", got)
				}

				// The next start of Marshal in the same project.
				next := NewWorkspace(runtime.Store(), w.projectID, "SESSION-after-crash")
				next.workDir = root
				defer next.Close()
				again := newFakeChatTransport()
				attachDurable(t, next, root, again)
				if card := next.recoverOpenAsk(); card != nil {
					next.answerAskBound(t.Context(), askAnswerBinding{Project: card.Project, ID: card.ID, Launch: card.Launch, Revision: card.Revision, Actor: "owner:tui"})
				}
				var passedOn []string
				if name == "answer" && stage == "waiting" {
					passedOn = []string{`Before Marshal was started again, the owner was asked "What now?" and answered "` + text + `".`}
					chatWaitFor(t, "the waiting answer to reach the next Marshal", func() bool {
						return len(again.sentTurns()) > 0 && next.currentAsk() == nil
					})
					// A further start has nothing left to send.
					third := NewWorkspace(runtime.Store(), w.projectID, "SESSION-third-start")
					third.workDir = root
					defer third.Close()
					later := newFakeChatTransport()
					attachDurable(t, third, root, later)
					defer func() {
						if got := later.sentTurns(); len(got) != 0 {
							t.Errorf("a further start sent %q", got)
						}
					}()
				}
				time.Sleep(3 * sayPoll)
				if got := again.sentTurns(); !slices.Equal(got, passedOn) {
					t.Fatalf("sent after the crash: %q, want %q", got, passedOn)
				}
				want := 0
				if stage == "after the write" {
					want = 1
				}
				if got := tr.sentTurns(); len(got) != want {
					t.Fatalf("written %d times, want %d: %q", len(got), want, got)
				}
				pending, err := next.handleViewChat(t.Context(), []string{"pending"})
				if err != nil {
					t.Fatal(err)
				}
				if saved := stage != "waiting" || sender.owner; saved && !strings.Contains(pending, text) {
					t.Fatalf("the unconfirmed message is not shown: %q", pending)
				}
			})
		}
	}
}

// While the Marshal answers, messages wait; each goes once, in order, when
// the turn before it ended. A waiting message changes nothing about whose
// turn is running.
func TestBoardMessagesWaitForTheRunningTurn(t *testing.T) {
	tr := newFakeChatTransport()
	w, runtime := durableChat(t, tr)
	if err := w.deliverNativeChatTurn(t.Context(), "a notice"); err != nil {
		t.Fatal(err)
	}
	w.sayToMarshal(t.Context(), "first")
	w.sayAs(t.Context(), "second", true)
	w.sayToMarshal(t.Context(), "third")
	for until := time.Now().Add(3 * sayPoll); time.Now().Before(until); time.Sleep(time.Millisecond) {
		if w.marshalTurnFromOwner() {
			t.Fatal("a waiting message made the running turn the owner's")
		}
	}
	if got := echoState(w, "first"); got != sayQueued {
		t.Fatalf("echo of a waiting message is %q", got)
	}
	if turns, err := pendingPasteIntents(runtime.ProjectRoot()); err != nil || len(turns) != 2 {
		t.Fatalf("the owner's waiting text is not saved: %+v %v", turns, err)
	}
	want := []string{"a notice"}
	for _, text := range []string{"first", "second", "third"} {
		if got := tr.sentTurns(); !slices.Equal(got, want) {
			t.Fatalf("sent %q, want %q", got, want)
		}
		endTurn(w, tr)
		want = append(want, text)
		chatWaitFor(t, text, func() bool { return len(tr.sentTurns()) == len(want) })
		chatWaitFor(t, "its echo", func() bool { return echoState(w, text) == saySent })
		if w.marshalTurnFromOwner() != (text != "second") {
			t.Fatalf("%q has the wrong author", text)
		}
	}
	if got := tr.sentTurns(); !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
	chatWaitFor(t, "the saved copies to go", func() bool {
		turns, err := pendingPasteIntents(runtime.ProjectRoot())
		return err == nil && len(turns) == 0
	})
}

// A notice about a request that is over is not sent.
func TestRequestNoticeEndsWithItsRequest(t *testing.T) {
	tr := newFakeChatTransport()
	w, _ := durableChat(t, tr)
	if err := w.deliverNativeChatTurn(t.Context(), "earlier"); err != nil {
		t.Fatal(err)
	}
	request, over := context.WithCancel(t.Context())
	w.sayTurn(t.Context(), chattransport.NewTurn("read the request"), request)
	over()
	endTurn(w, tr)
	chatWaitFor(t, "the queue to empty", func() bool {
		w.say.mu.Lock()
		defer w.say.mu.Unlock()
		return len(w.say.pending) == 0 && !w.say.running
	})
	if got := tr.sentTurns(); len(got) != 1 || echoState(w, "read the request") != "" {
		t.Fatalf("sent %q, echoes %+v", got, w.sayEchoList())
	}
}

// A message that was certainly not sent comes back into the line and can be
// sent again; one that may have arrived is never repeated.
func TestBoardMessageFailureIsTold(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		says string
	}{
		"refused":   {chattransport.Refuse(errors.New("no such model")), "was not sent"},
		"uncertain": {errors.New("the pipe broke"), "not known whether"},
	} {
		t.Run(name, func(t *testing.T) {
			tr := &failingTransport{newFakeChatTransport(), tc.err}
			w, _ := durableChat(t, tr)
			w.sayToMarshal(t.Context(), "hello there")
			chatWaitFor(t, "the outcome", func() bool { return strings.Contains(quitOutput(w), tc.says) })
			time.Sleep(3 * sayPoll)
			if got := tr.sentTurns(); len(got) != 1 {
				t.Fatalf("tried %d times", len(got))
			}
			if w.composer.Text() != "hello there" || echoState(w, "hello there") != sayFailed {
				t.Fatalf("line %q, echoes %+v", w.composer.Text(), w.sayEchoList())
			}
			w.chat.mu.Lock()
			thinking := w.chat.view.Thinking()
			w.chat.mu.Unlock()
			if name == "refused" && thinking {
				t.Fatal("the chat shows an answer coming for a message it refused")
			}
			pending, err := w.handleViewChat(t.Context(), []string{"pending"})
			if err != nil || strings.Contains(pending, "hello there") != (name == "uncertain") {
				t.Fatalf("pending: %q %v", pending, err)
			}
			if n := strings.Count(pending, "hello there"); n > 1 {
				t.Fatalf("listed %d times: %q", n, pending)
			}
		})
	}
}

// A deliverer that is stopped releases the queue and says that the message
// was not sent, so nothing shows "sending" forever.
func TestStoppedDelivererReleasesQueue(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	withDrawnChat(t, w)
	w.chat.mu.Lock()
	w.chat.turnRunning = true
	w.chat.mu.Unlock()
	turn := chattransport.NewTurn("hello")
	turn.Owner = true
	w.say.mu.Lock()
	w.say.pending, w.say.running = []sayItem{{id: 1, messageID: turn.ID, turn: turn, at: time.Now()}}, true
	w.say.mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w.deliverSaid(ctx)
	w.say.mu.Lock()
	running, pending := w.say.running, len(w.say.pending)
	w.say.mu.Unlock()
	if running || pending != 0 {
		t.Fatalf("running %v with %d messages left", running, pending)
	}
	if e := w.sayEchoList()[0]; e.State != sayFailed || e.Why == "" || strings.Contains(e.Why, "context") {
		t.Fatalf("echo %+v", e)
	}
}

// An answer that waits goes once when the Marshal is free; a refused one
// leaves the card open.
func TestAskAnswerWaitsForTheRunningTurn(t *testing.T) {
	tr := newFakeChatTransport()
	w, _ := durableChat(t, tr)
	if err := w.deliverNativeChatTurn(t.Context(), "earlier"); err != nil {
		t.Fatal(err)
	}
	w.openAsk(portableAskProposal(t, "What now?", `[{"key":"enter","label":"go on"},{"key":"s","label":"stop"}]`))
	w.answerAsk(0)
	w.answerAsk(0)
	if card := w.currentAsk(); !card.answerPending() {
		t.Fatalf("the answer does not wait: %+v", card)
	}
	endTurn(w, tr)
	chatWaitFor(t, "the answer", func() bool { return w.currentAsk() == nil })
	if got := tr.sentTurns(); !slices.Equal(got, []string{"earlier", "go on"}) {
		t.Fatalf("sent %q", got)
	}

	bad := &failingTransport{newFakeChatTransport(), chattransport.Refuse(errors.New("no such model"))}
	w, _ = durableChat(t, bad)
	w.openAsk(portableAskProposal(t, "What now?", `[{"key":"enter","label":"go on"},{"key":"s","label":"stop"}]`))
	w.answerAsk(0)
	if card := w.currentAsk(); card == nil || card.answerPending() || card.RequestReceipt.DeliveryState != "failed" {
		t.Fatalf("refused answer: %+v", card)
	}
	bad.err = nil
	w.answerAsk(0)
	if w.currentAsk() != nil {
		t.Fatal("a refused answer could not be given again")
	}
}

// Answers an earlier version typed into the chat's own window: one that may
// have arrived is never sent again, one that never left is not sent, and
// neither keeps the card on the Board for good.
func TestOldAskAnswersReadTruthfully(t *testing.T) {
	for state, want := range map[string]string{oldAskAnswerPasted: "journaled", app.OwnerAnswerQueued: "failed"} {
		t.Run(state, func(t *testing.T) {
			w, runtime := realControlWorkspace(t, "SESSION-old-answer", false)
			w.openAsk(portableAskProposal(t, "What now?", `[{"key":"enter","label":"go on"},{"key":"s","label":"stop"}]`))
			card := w.currentAsk()
			rec, _ := w.askRecordByID(card.ID)
			rec.RequestReceipt = &askRequestReceipt{ReceiptID: "old", Label: "go on", Actor: "owner:tui", Receiver: oldAskReceiverPrefix + "%5", DeliveryState: state}
			if err := w.persistAskRecordLocked(&rec); err != nil {
				t.Fatal(err)
			}
			next := NewWorkspace(runtime.Store(), w.projectID, "SESSION-new-version")
			next.workDir = runtime.ProjectRoot()
			defer next.Close()
			tr := withDrawnChat(t, next)
			got := next.recoverOpenAsk()
			if got == nil || got.answerPending() || got.RequestReceipt.DeliveryState != want {
				t.Fatalf("read as %+v", got)
			}
			next.answerAsk(0)
			if sent := tr.sentTurns(); len(sent) != 0 {
				t.Fatalf("sent %q", sent)
			}
			next.clearAsk()
			if next.currentAsk() != nil {
				t.Fatal("the card cannot be retired")
			}
		})
	}
}

// The Web says "queued" for a message that waits and "sent" only for one
// that goes out.
func TestWebSaysAWaitingMessageIsQueued(t *testing.T) {
	tr := newFakeChatTransport()
	w, _ := durableChat(t, tr)
	if res := w.webDeliverChat("first"); res.Status != "sent" {
		t.Fatalf("free chat: %+v", res)
	}
	chatWaitFor(t, "the first message", func() bool { return len(tr.sentTurns()) == 1 })
	if res := w.webDeliverChat("second"); res.Status != "queued" || !strings.Contains(res.Text, "when the current answer ends") {
		t.Fatalf("busy chat: %+v", res)
	}
	if got := tr.sentTurns(); len(got) != 1 {
		t.Fatalf("sent %q", got)
	}
	endTurn(w, tr)
	chatWaitFor(t, "the second message", func() bool { return len(tr.sentTurns()) == 2 })
}

// A window that opens while an answer waits in the host leaves it there: the
// saved answer still waits, so a host that dies before it sent it can pass it on.
func TestAttachedWindowLeavesAWaitingAnswerToItsHost(t *testing.T) {
	tr := &stuckTransport{fakeChatTransport: newFakeChatTransport(), entered: make(chan string, 4), release: make(chan struct{})}
	host, runtime := durableChat(t, tr)
	t.Cleanup(func() { close(tr.release) })
	go func() { _ = host.deliverNativeChatTurn(context.Background(), "earlier") }()
	<-tr.entered
	host.openAsk(portableAskProposal(t, "What now?", `[{"key":"enter","label":"go on"},{"key":"s","label":"stop"}]`))
	host.answerAsk(0)
	id := host.currentAsk().ID

	if err := saveChatBinding(runtime.ProjectRoot(), chatBinding{Provider: "codex", Conversation: "chat-1"}); err != nil {
		t.Fatal(err)
	}
	window := NewWorkspace(runtime.Store(), host.projectID, "SESSION-second-window")
	window.workDir = runtime.ProjectRoot()
	window.AttachRuntime(runtime, host.projectIdentity)
	t.Cleanup(window.Close)
	window.AttachExecutionClient(&restartingHost{hub: control.NewHub("one", 32), epoch: "one"})
	chatWaitFor(t, "the window to draw the conversation", func() bool { return window.chatNow() != nil })
	time.Sleep(3 * sayPoll)
	if saved, ok := host.loadAskRecordFromStore(id); !ok || saved.Status != askStatusOpen || !saved.RequestReceipt.IsQueued() {
		t.Fatalf("the window settled the host's answer: %+v %+v", saved, saved.RequestReceipt)
	}
}

// The next Marshal refuses the note with a waiting answer: the answer stays
// saved, is not tried again there, and goes to the chat after it, once.
func TestAWaitingAnswerThatIsRefusedGoesToTheNextChat(t *testing.T) {
	old := newFakeChatTransport()
	w, _ := durableChat(t, old)
	if err := w.deliverNativeChatTurn(t.Context(), "earlier"); err != nil {
		t.Fatal(err)
	}
	w.openAsk(portableAskProposal(t, "What now?", `[{"key":"enter","label":"go on"},{"key":"s","label":"stop"}]`))
	id := w.currentAsk().ID
	saved := w.chatBinding.beginModeWrite()
	w.answerAsk(0)
	refuses := &failingTransport{newFakeChatTransport(), chattransport.Refuse(errors.New("no such model"))}
	w.attachNativeChat(refuses, w.providerRoot(), nil, nil, nil, nil, "", false, "codex")
	saved()
	chatWaitFor(t, "the refusal to be told", func() bool { return strings.Contains(quitOutput(w), "It stays saved") })
	time.Sleep(3 * sayPoll)
	if got := refuses.sentTurns(); len(got) != 1 {
		t.Fatalf("tried %d times: %q", len(got), got)
	}
	if rec, ok := w.loadAskRecordFromStore(id); !ok || rec.Status != askStatusOpen || !rec.RequestReceipt.IsQueued() {
		t.Fatalf("the refused answer is not kept: %+v", rec)
	}
	next := replaceChat(t, w)
	chatWaitFor(t, "the answer in the chat after it", func() bool { return turnsWith(next, `answered "go on"`) == 1 && w.currentAsk() == nil })
}
