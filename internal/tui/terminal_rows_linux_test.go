package tui

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// Going back offers the messages of a long conversation, not only those of the
// last page.
func TestGoingBackOffersMessagesOfEarlierPages(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "back-pages")
	h := &journalHost{hub: control.NewHub("one", 32), epoch: "one"}
	h.add(control.JournalRecord{Turn: "m1", State: "running", Text: "the first question"})
	for range 2 * control.MaxSessionPage {
		h.add(control.JournalRecord{Turn: "m1", Kind: "text", Text: "a step"})
	}
	h.add(control.JournalRecord{Turn: "m2", State: "running", Text: "the last question"})
	w.executionClient = h
	w.screen, w.homeBoard = NewScreen(nil), true
	w.uiEvents = make(chan func(), 8)
	done := make(chan error, 1)
	go func() {
		_, err := w.listMessages(t.Context(), "chat-1")
		done <- err
	}()
	for open := true; open; {
		select {
		case fn := <-w.uiEvents:
			fn()
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			open = false
		}
	}
	shown := StripANSI(strings.Join(w.palette.Render(120, 30), "\n"))
	last, first := strings.Index(shown, "the last question"), strings.Index(shown, "the first question")
	if last < 0 || first < last {
		t.Errorf("the list offers:\n%s", shown)
	}
}

// A paste that was cut is told in the Console as an answer, which stays until
// the owner closes it. A note of the chat view goes with the next one.
func TestCutPasteIsToldInTheConsole(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "cut-paste")
	h := &journalHost{hub: control.NewHub("one", 32), epoch: "one"}
	h.add(control.JournalRecord{Kind: "session"})
	w.executionClient = h
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.homeBoard, w.state.Marshal = true, &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	if _, err := w.handleCommand(t.Context(), "/view console"); err != nil {
		t.Fatal(err)
	}
	w.focusNativeChat(true)
	if mountedThreadFrame(w); w.homeThread() == nil {
		t.Fatal("the Console does not show the conversation")
	}
	w.notePasteCut("half")
	w.chatNote(chat.Note, "a later note")
	const told = "The paste arrived incomplete"
	if shown := mountedThreadFrame(w); !strings.Contains(shown, told) || !strings.Contains(w.boardAnswerText(), told) {
		t.Errorf("the answer is %q, the Console shows:\n%s", w.boardAnswerText(), shown)
	}
}

// askingHost tells when the window reads the requests of the agents.
type askingHost struct {
	*journalHost
	read chan time.Time
}

func (h *askingHost) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if _, ok := c.Operation.(control.ListPermissions); ok {
		select {
		case h.read <- time.Now():
		case <-ctx.Done():
		}
	}
	return h.journalHost.SessionOperation(ctx, c)
}

// A window reads the requests every fifth look, and at once when something
// changed: a new request does not wait for its card.
func TestNewRequestIsReadAtTheNextLook(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "request-at-once")
	h := &askingHost{&journalHost{hub: control.NewHub("one", 32), epoch: "one"}, make(chan time.Time)}
	w.executionClient = h
	w.followHostView(h)
	last := <-h.read
	// Without a change the next read is five looks away. A busy machine makes
	// a gap longer, never shorter, so one short gap is the proof.
	for n := range 20 {
		if err := rt.Store().RecordMarshalProposalMarker(t.Context(), w.projectID, "synthetic", strconv.Itoa(n), ""); err != nil {
			t.Fatal(err)
		}
		at := <-h.read
		if at.Sub(last) < 3*hostViewEvery {
			return
		}
		last = at
	}
	t.Error("a change was not followed by a read of the requests")
}
