package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// unsentChat is a provider that answers the next message with an error.
type unsentChat struct {
	*fakeChatTransport
	next chan error
}

func (f *unsentChat) Send(ctx context.Context, turn chattransport.Turn) error {
	select {
	case err := <-f.next:
		return err
	default:
		return f.fakeChatTransport.Send(ctx, turn)
	}
}

// unsentHostedChat opens a conversation in the window's own host with such a
// provider.
func unsentHostedChat(t *testing.T, session string) (*Workspace, *unsentChat) {
	t.Helper()
	w, _ := realControlWorkspace(t, session, false)
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	fake := &unsentChat{fakeChatTransport: hostedFake(t, w), next: make(chan error, 1)}
	standInProvider(t, func(string) (chattransport.Transport, error) { return fake, nil })
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	return w, fake
}

func ownerSends(t *testing.T, w *Workspace, text string) {
	t.Helper()
	turn := chattransport.NewTurn(text)
	turn.Owner = true
	if receipt := w.sendMarshalChat(t.Context(), w.chatNow(), turn); receipt.State != app.ChatAccepted {
		t.Fatalf("%q was not saved: %v", text, receipt.Err)
	}
}

// waitingMessage waits for one message of the list and returns it with its line
// in /view chat pending.
func waitingMessage(t *testing.T, w *Workspace, text, state string) (m openMessage, line string) {
	t.Helper()
	chatWaitFor(t, text+" as "+state, func() bool {
		open, err := w.openMessages(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, m = range open {
			if string(m.Text) == text && string(m.State) == state {
				return true
			}
		}
		return false
	})
	for _, line = range w.waitingLines(t.Context()) {
		if strings.Contains(line, string(m.ID)) {
			return m, line
		}
	}
	t.Fatalf("%q is not listed: %q", text, w.waitingLines(t.Context()))
	return m, ""
}

// The owner reads what became of a message that the Marshal did not get, and the
// command that settles it.
func TestOwnerReadsWhatBecameOfAMessage(t *testing.T) {
	w, fake := unsentHostedChat(t, "SESSION-unsent")

	fake.next <- chattransport.Refuse(errors.New("too long for this provider"))
	ownerSends(t, w, "the refused one")
	refused, line := waitingMessage(t, w, "the refused one", string(hostlog.MessageRefused))
	if !strings.Contains(line, "was refused") {
		t.Fatalf("pending: %q", line)
	}
	said := func(id control.Ref, words string) func() bool {
		return func() bool {
			w.chat.mu.Lock()
			defer w.chat.mu.Unlock()
			for _, e := range w.chat.view.Entries() {
				if e.Role == chat.Error && strings.Contains(e.Text, words) && strings.Contains(e.Text, "/view chat resolve "+string(id)) {
					return true
				}
			}
			return false
		}
	}
	chatWaitFor(t, "the words for a refused message", said(refused.ID, `The Marshal did not take your message "the refused one"`))

	fake.next <- errors.New("the pipe broke")
	ownerSends(t, w, "the uncertain one")
	uncertain, line := waitingMessage(t, w, "the uncertain one", string(hostlog.MessageUncertain))
	if !strings.Contains(line, "may not have arrived") {
		t.Fatalf("pending: %q", line)
	}
	chatWaitFor(t, "the words for an uncertain message", said(uncertain.ID, `It is not known whether your message "the uncertain one" reached the Marshal. It was not sent again`))

	ownerSends(t, w, "the waiting one")
	if _, line = waitingMessage(t, w, "the waiting one", string(hostlog.MessageIntent)); !strings.Contains(line, " waits: the waiting one") {
		t.Fatalf("pending: %q", line)
	}
	if sent := fake.sentTurns(); len(sent) != 0 {
		t.Fatalf("something went out past an uncertain message: %q", sent)
	}

	for _, id := range []control.Ref{refused.ID, uncertain.ID} {
		answer, err := w.handleViewChat(t.Context(), []string{"resolve", string(id)})
		if err != nil || !strings.Contains(answer, "it is not sent again") {
			t.Fatalf("resolve: %q %v", answer, err)
		}
	}
	chatWaitFor(t, "the waiting message", func() bool { return len(fake.sentTurns()) == 1 })
	if sent := fake.sentTurns(); sent[0] != "the waiting one" {
		t.Fatalf("sent %q", sent)
	}
	fake.events <- chattransport.Event{Kind: chattransport.EventResult}
	chatWaitFor(t, "the empty list", func() bool { return len(w.waitingLines(t.Context())) == 0 })
}

// A notice of Marshal that got lost is a line in Activity and never a question
// to the owner in the chat.
func TestLostNoticeIsOnlyALineInActivity(t *testing.T) {
	w, _ := unsentHostedChat(t, "SESSION-lost-notice")
	w.hostedUnsent(w.hostedView(), hostlog.QueuedMessage{ID: "n-1", Notice: true, State: hostlog.MessageUncertain, Text: hostlog.Payload("the build is done")})
	if got := ruleActivity(w); !strings.Contains(got, `Marshal's notice "the build is done" may not have reached the Marshal chat`) {
		t.Fatalf("Activity: %q", got)
	}
	if roles := chatRoles(w, "the build is done"); len(roles) != 0 {
		t.Fatalf("the notice is in the chat as %v", roles)
	}
	// A conversation that is not shown any more says nothing here.
	w.hostedUnsent(newHostChatView(nil), hostlog.QueuedMessage{ID: "m-1", State: hostlog.MessageRefused, Text: hostlog.Payload("of another chat")})
	if roles := chatRoles(w, "of another chat"); len(roles) != 0 {
		t.Fatal("a message of another conversation is told here")
	}
}

// The same words from two terminals are two messages, and each is drawn once.
func TestSameWordsFromTwoTerminals(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-same-words", false)
	w.screen = NewScreen(nil)
	hostedFake(t, w)
	if err := saveChatBinding(w.providerRoot(), chatBinding{Provider: "codex", Conversation: "chat-1"}); err != nil {
		t.Fatal(err)
	}
	host := &attachedHost{hub: control.NewHub("epoch", 16)}
	host.add(control.JournalRecord{Turn: "one", State: "running", Text: "go on"}, control.JournalRecord{Turn: "one", Kind: "result"},
		control.JournalRecord{Turn: "two", State: "running", Text: "go on"}, control.JournalRecord{Turn: "two", Kind: "text", Message: "m1", Text: "both seen"},
		control.JournalRecord{Turn: "two", Kind: "result"})
	w.AttachExecutionClient(host)
	chatWaitFor(t, "the conversation", func() bool { return len(chatRoles(w, "both seen")) == 1 })
	if n := len(chatRoles(w, "go on")); n != 2 {
		t.Fatalf("two messages are on the screen %d times", n)
	}
}

// The terminal and the Web Board answer one request at the same moment: the provider gets one of them,
// and the card closes everywhere.
func TestRequestAnsweredTwiceAtOnce(t *testing.T) {
	w, fake := unsentHostedChat(t, "SESSION-two-answers")
	ownerSends(t, w, "do it")
	chatWaitFor(t, "the turn", func() bool { return len(fake.sentTurns()) == 1 })
	fake.perms <- chattransport.PermissionAsk{ID: "ask-1", Provider: "codex", ToolName: "Bash", Input: json.RawMessage(`{"command":"make check"}`), Summary: "make check"}
	var req permission.Request
	waits := func() bool {
		w.permissions.mu.Lock()
		defer w.permissions.mu.Unlock()
		for _, r := range w.permissions.inbox {
			if r.ApprovalBinding == "ask-1" {
				req = r
				return true
			}
		}
		return false
	}
	chatWaitFor(t, "the request", waits)

	conversation := w.hostedView().ConversationID()
	card := inboxDecision(boardmodel.NewInboxItem(req))
	errs := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, answer := range []func() error{
		func() error { _, err := w.decideFromYou(t.Context(), card, true, ""); return err },
		func() error {
			_, err := w.sessionOperation(t.Context(), conversation, control.AnswerPermission{ID: "ask-1", Allow: false})
			return err
		},
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = answer()
		}()
	}
	close(start)
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("both answers ended the same way: %v; %v", errs[0], errs[1])
	}
	if d, ok := fake.decision("ask-1"); !ok || d.Allow != (errs[0] == nil) {
		t.Fatalf("the provider got %+v %v after %v", d, ok, errs)
	}
	chatWaitFor(t, "the card to close", func() bool { return !waits() })
	w.chat.mu.Lock()
	left := len(w.chat.asks)
	w.chat.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d requests are still open", left)
	}
}
