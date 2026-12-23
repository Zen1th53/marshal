//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// listHost is a host with these conversations.
type listHost struct {
	*journalHost
	list control.SessionList
}

func (h *listHost) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if _, ok := c.Operation.(control.ListSessions); ok {
		return control.SessionReply{State: control.Completed, Sessions: &h.list}, nil
	}
	return h.journalHost.SessionOperation(ctx, c)
}

// /sessions ordered from the Web answers with the list as text and opens no list
// on the terminal's screen.
func TestSessionsOrderedFromTheWebGivesText(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "web-sessions")
	t.Cleanup(w.Close)
	at := time.Date(2025, 3, 4, 12, 0, 0, 0, time.Local)
	host := &listHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}, list: control.SessionList{
		Sessions: []control.SessionEntry{
			{Session: "chat-1", Provider: "codex", Title: "The first question", UpdatedAt: at, Open: new(true)},
			{Session: "chat-2", Provider: "claude", Title: "Another", OwnName: "Release notes", Pinned: true, UpdatedAt: at},
			{Session: "chat-3", Provider: "claude", UpdatedAt: at, Recovery: control.SessionRecovery{State: "refused"}},
		}, More: true}}
	w.executionClient = host
	web := context.WithValue(t.Context(), commandSourceKey{}, commandSourceWeb)
	text, err := w.cmd.Handle(web, "/sessions")
	want := strings.Join([]string{
		"Conversations of this project (3):",
		"  The first question · Codex · open now",
		"    /sessions open chat-1",
		"  Pinned · Release notes · Claude · 4 Mar 2025",
		"    /sessions open chat-2",
		"  Without a title · Claude · 4 Mar 2025, not continued",
		"    /sessions open chat-3",
		"  Older conversations are not shown.",
	}, "\n")
	if err != nil || strings.TrimSpace(text) != want {
		t.Errorf("%v, text\n%s\nwant\n%s", err, text, want)
	}
	if w.palette.IsOpen() {
		t.Error("the terminal opened a list")
	}
	host.list = control.SessionList{Sessions: []control.SessionEntry{}}
	if text, err := w.cmd.Handle(web, "/sessions"); err != nil || strings.TrimSpace(text) != "This project has no conversation yet." {
		t.Errorf("without a conversation: %q, %v", text, err)
	}
}

// The machine's warning that the host has for its conversation is in the frame
// of the page while it stands.
func TestWebShowsTheMachineWarningOfAHostedConversation(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "web-machine-warning")
	t.Cleanup(w.Close)
	host := &composerHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}}
	warn := func(warnings ...control.HostWarning) {
		host.mu.Lock()
		host.facts.Signals.Warnings = warnings
		host.mu.Unlock()
	}
	warn(control.HostWarning{Rule: "memory_available_low", Reason: "Memory is running low", Reading: "3 GB of 66 GB memory free", Suggestion: "Close programs you do not need, or use fewer workers"})
	host.turn(1)
	w.executionClient = host
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	page := openWebPage(t, w)
	var got []webboard.ConversationWarning
	read := func() bool {
		f := page.frame()
		if f.Conversation == nil || f.Conversation.Facts == nil {
			return false
		}
		got = f.Conversation.Facts.Signals.Warnings
		return true
	}
	waitUntil(t, "the warning", func() bool { return read() && len(got) == 1 })
	if want := (webboard.ConversationWarning{Rule: "memory_available_low", Reason: "Memory is running low", Reading: "3 GB of 66 GB memory free", Suggestion: "Close programs you do not need, or use fewer workers"}); got[0] != want {
		t.Errorf("the page gets %+v", got[0])
	}
	warn()
	host.turn(2)
	waitUntil(t, "the end of the warning", func() bool { return read() && len(got) == 0 })
}
