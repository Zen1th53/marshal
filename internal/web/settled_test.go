package web_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// cutOff is a conversation whose only message was cut off by the end of Marshal.
type cutOff struct {
	mu     sync.Mutex
	turn   web.Turn
	events chan web.Event // while another window lets the message go again
}

func (c *cutOff) needs() web.Needs {
	needs := newOutside().needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return []web.Turn{c.turn}, nil
	}
	settled := func(string, string) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.turn.CutOff {
			return errors.New("This message was already settled.")
		}
		return nil
	}
	needs.Conversation.CutOffs = func() ([]web.CutOff, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return []web.CutOff{{Conversation: "kept-1", Title: "The build", Second: !c.turn.CutOff}}, nil
	}
	needs.Conversation.SendAgain, needs.Conversation.Leave = settled, settled
	needs.Conversation.Follow = func(context.Context, string) (<-chan web.Event, bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.events, c.events != nil
	}
	return needs
}

func (c *cutOff) set(change func()) { c.mu.Lock(); change(); c.mu.Unlock() }

func openCutOff(t *testing.T) (*cutOff, *page) {
	t.Helper()
	c := &cutOff{turn: web.Turn{ID: "t1", Text: "Build it", Engine: "claude", State: web.TurnStopped, CutOff: true, EndedByMarshal: true}}
	_, p := openWith(t, c.needs())
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	p.shows("conversation.queue.0.state", "uncertain")
	return c, p
}

// The other window let the message be: the card goes here by itself, and until then a
// press on it says so and takes it away.
func TestACutOffMessageIsLeftInAnotherWindow(t *testing.T) {
	t.Parallel()
	c, p := openCutOff(t)
	id := p.shows("conversation.queue.0.id", "t1")
	c.set(func() { c.turn.CutOff = false })
	p.says(p.json("POST", "/api/conversation", fields{"action": "arrived", "message": "t1", "request": "r1", "conversation": at(id, "conversation.id")}), "refused", "already settled")
	board := p.shows("conversation.queue.0", nil)
	if at(board, "thread.turns.0.prompt") != "Build it" || at(board, "thread.turns.1") != nil {
		t.Errorf("the conversation is %v", at(board, "thread.turns"))
	}

	c, p = openCutOff(t)
	c.set(func() { c.turn.CutOff = false })
	// It is looked for every few seconds, with nobody pressing anything.
	p.waitFor("the card to go", func() bool { return at(p.json("GET", "/api/board", nil), "conversation.queue.0") == nil })
}

// The other window sent it again. The same turn goes on here, and its end stays.
func TestACutOffMessageIsSentInAnotherWindow(t *testing.T) {
	t.Parallel()
	c, p := openCutOff(t)
	events := make(chan web.Event, 4)
	c.set(func() {
		c.turn.CutOff, c.turn.EndedByMarshal, c.turn.State, c.events = false, false, web.TurnRunning, events
	})
	events <- web.Event{Kind: web.TextPiece, Text: "Built."}
	board := p.shows("thread.turns.0.blocks.0.text", "Built.")
	if at(board, "conversation.queue.0") != nil || at(board, "thread.turns.1") != nil || at(board, "console.run") != "working" {
		t.Errorf("the message still waits: %v, %v", at(board, "conversation.queue"), at(board, "thread.turns"))
	}
	c.set(func() { c.events = nil })
	events <- web.Event{Kind: web.Finished}
	close(events)
	p.shows("thread.turns.0.state", "complete")
}

// What nobody has settled stays, however often it is looked at.
func TestACutOffMessageStaysUntilItIsSettled(t *testing.T) {
	t.Parallel()
	c, p := openCutOff(t)
	looked := 0
	c.set(func() { c.turn.Facts.TokensIn = 7 })
	needs := c.needs()
	needs.Conversation.Leave = func(string, string) error { looked++; return errors.New("The disk is full.") }
	_, p = openWith(t, needs)
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	p.shows("conversation.queue.0.state", "uncertain")
	p.says(p.json("POST", "/api/conversation", fields{"action": "arrived", "message": "t1", "request": "r2", "conversation": at(p.shows("conversation.queue.0.id", "t1"), "conversation.id")}), "refused", "disk is full")
	if p.shows("conversation.queue.0.state", "uncertain"); looked != 1 {
		t.Errorf("it was asked %d times", looked)
	}
}
