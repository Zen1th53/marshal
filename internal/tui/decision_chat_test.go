package tui

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// chatDouble is a Marshal chat with no provider behind it. It keeps every
// message it is given, and onSend decides how a message goes.
type chatDouble struct {
	chattransport.Transport
	session string
	events  chan chattransport.Event
	perms   chan chattransport.PermissionAsk

	mu     sync.Mutex
	turns  []chattransport.Turn
	onSend func(context.Context, chattransport.Turn) error
}

func (c *chatDouble) Send(ctx context.Context, turn chattransport.Turn) error {
	c.mu.Lock()
	c.turns = append(c.turns, turn)
	onSend := c.onSend
	c.mu.Unlock()
	if onSend != nil {
		return onSend(ctx, turn)
	}
	return nil
}
func (c *chatDouble) Events() <-chan chattransport.Event              { return c.events }
func (c *chatDouble) Permissions() <-chan chattransport.PermissionAsk { return c.perms }
func (c *chatDouble) SessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session
}
func (c *chatDouble) Close() error { return nil }

func (c *chatDouble) setSession(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.session = id
}

func (c *chatDouble) sendWith(fn func(context.Context, chattransport.Turn) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onSend = fn
}

// texts are the messages the chat was given, in order.
func (c *chatDouble) texts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, turn := range c.turns {
		out = append(out, turn.Text)
	}
	return out
}

// openChat runs a Marshal chat of provider in w. dir is its launch, or nil for
// a chat without one.
func openChat(t *testing.T, w *Workspace, provider, session string, dir *briefingDir) *chatDouble {
	t.Helper()
	c := &chatDouble{session: session, events: make(chan chattransport.Event, 16), perms: make(chan chattransport.PermissionAsk, 1)}
	w.chat.mu.Lock()
	previous := w.chat.cancel
	w.chat.mu.Unlock()
	if previous != nil {
		previous()
	}
	root := ""
	if w.runtime != nil {
		root = w.runtime.ProjectRoot()
	}
	w.attachNativeChat(c, root, dir, nil, nil, nil, "", false, provider)
	w.activateNativeProposalMCP(dir)
	t.Cleanup(w.stopNativeChat)
	// A chat that opens first reads the proposal files in the background, then
	// its events. A test that writes a file must not meet that first read.
	c.events <- chattransport.Event{Kind: "synthetic_opened"}
	for deadline := time.Now().Add(10 * time.Second); len(c.events) > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the chat does not read its events")
		}
	}
	return c
}

// holdChat puts a running chat in w without reading from it.
func holdChat(w *Workspace, provider, session string, dir *briefingDir) *chatDouble {
	c := &chatDouble{session: session}
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	w.chat.tr, w.chat.provider, w.chat.dir, w.chat.status = c, provider, dir, "live"
	return c
}

// openedChat is the chat openChat runs in w.
func openedChat(t *testing.T, w *Workspace) *chatDouble {
	t.Helper()
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	c, ok := w.chat.tr.(*chatDouble)
	if !ok {
		t.Fatalf("no chat is open: %T", w.chat.tr)
	}
	return c
}

// sentToChat waits until the open chat has at least want messages, which
// Marshal sends in the background, and returns them.
func sentToChat(t *testing.T, w *Workspace, want int) []string {
	t.Helper()
	c := openedChat(t, w)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && len(c.texts()) < want; {
		time.Sleep(5 * time.Millisecond)
	}
	return c.texts()
}

// endChatTurn has the chat finish the message it works on.
func endChatTurn(w *Workspace) {
	w.applyChatEvent(chattransport.Event{Kind: chattransport.EventResult})
}

func chatTurnRunning(w *Workspace) bool {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.turnRunning
}
