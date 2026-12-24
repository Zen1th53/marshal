package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

// lostClient is a host that came back after a crash: one message is uncertain,
// and two wait behind it.
type lostClient struct {
	*clickClient
	stopped bool // the host does not run the conversation
}

func (c *lostClient) SessionOperation(ctx context.Context, command control.SessionCommand) (control.SessionReply, error) {
	switch op := command.Operation.(type) {
	case control.ReadJournal:
		return control.SessionReply{Journal: &control.JournalPage{}}, nil
	case control.ReadFacts, control.ListPermissions:
		return control.SessionReply{}, nil
	case control.ListQueue:
		return control.SessionReply{Queue: &control.MessageQueue{Messages: []control.QueuedMessage{
			{ID: "waits-1", State: "intent", Revision: 1}, {ID: "waits-2", State: "intent", Revision: 1},
			{ID: "lost", State: "uncertain", Text: "tell a story"}}}}, nil
	case control.ResumeSession:
		c.stopped = false
	case control.SendMessageAgain, control.MessageArrived:
		if c.stopped {
			c.did <- op
			return control.SessionReply{}, model.ErrUnavailable
		}
	}
	return c.clickClient.SessionOperation(ctx, command)
}

func lostSession(t *testing.T) (*handSession, *lostClient) {
	t.Helper()
	s, inner := clickSession(t)
	client := &lostClient{clickClient: inner}
	s.w.executionClient, s.client = client, client
	s.view.SetThinking(true)
	s.refresh(t.Context())
	return s, client
}

// After a crash in the middle of an answer the conversation says what it waits
// for, and one click decides.
func TestLostMessageAsksWithOneClick(t *testing.T) {
	const settled = 2 * handCardSettles
	s, client := lostSession(t)
	shown := strings.Join(s.screen(100), "\n")
	for _, want := range []string{"was cut off", "tell a story", "2 messages after it wait until you choose", "y send it again", "n leave it"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the screen lacks %q:\n%s", want, shown)
		}
	}
	if s.view.Thinking() {
		t.Error("the header says thinking while nothing goes on")
	}
	clickOn(t, s, 100, "send it again", 0)
	select {
	case op := <-client.did:
		t.Fatalf("a click right after the card appeared did %+v", op)
	case <-time.After(50 * time.Millisecond):
	}
	s.view.SetDraft("half a message", 0)
	clickOn(t, s, 100, "send it again", settled)
	if op, ok := client.next(t).(control.SendMessageAgain); !ok || op.Message != "lost" || op.NewID == "" || op.NewID == "lost" {
		t.Errorf("the click did %+v", op)
	}
	if s.view.Text() != "half a message" {
		t.Errorf("the draft is %q", s.view.Text())
	}

	s, client = lostSession(t)
	client.stopped = true
	clickOn(t, s, 100, "leave it", settled)
	want := control.MessageArrived{Message: "lost"}
	if first, second, third := client.next(t), client.next(t), client.next(t); first != want || second != (control.ResumeSession{}) || third != want {
		t.Errorf("in a host that does not run it the click did %+v, %+v, %+v", first, second, third)
	}
}

// The whole way through a host: the provider dies in an answer, the next message
// waits, and goes out after the click.
func TestQueueMovesAfterALostAnswer(t *testing.T) {
	w, opened := ownChatWindow(t)
	if _, err := w.openProviderCommand(t.Context(), "claude", []string{"--", "tell a story"}); err != nil {
		t.Fatal(err)
	}
	fake := opened()[0]
	chatWaitFor(t, "the message", func() bool { return slices.Contains(fake.sentTurns(), "tell a story") })
	fake.events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: "synthetic-session"}
	fake.events <- chattransport.Event{Kind: chattransport.EventText, Text: "Once upon"}
	fake.events <- chattransport.Event{Kind: chattransport.EventExit, IsError: true}
	sent := func(text string) bool {
		return slices.ContainsFunc(opened(), func(f *fakeChatTransport) bool { return slices.Contains(f.sentTurns(), text) })
	}
	w.handShown().say(t.Context(), "which word was it?")
	chatWaitFor(t, "the card", func() bool {
		shown := windowText(w)
		return strings.Contains(shown, "1 message after it waits") && !strings.Contains(shown, "thinking")
	})
	if sent("which word was it?") {
		t.Fatal("the second message went out before the owner's word")
	}
	time.Sleep(handCardSettles + 50*time.Millisecond)
	clickWindow(t, w, "n leave it")
	chatWaitFor(t, "the second message", func() bool { return sent("which word was it?") })
	chatWaitFor(t, "the card to go", func() bool { return !strings.Contains(windowText(w), "n leave it") })
}
