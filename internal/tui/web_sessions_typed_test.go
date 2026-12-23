//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// emptyProjectHost is a host without a conversation.
type emptyProjectHost struct{ *journalHost }

func (h emptyProjectHost) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if _, ok := c.Operation.(control.ListSessions); ok {
		return control.SessionReply{State: control.Completed, Sessions: &control.SessionList{Sessions: []control.SessionEntry{}}}, nil
	}
	return h.journalHost.SessionOperation(ctx, c)
}

// /sessions typed into the Web message box is Marshal's command and no message.
func TestWebTypedSessionsGivesTheList(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "web-sessions-typed")
	t.Cleanup(w.Close)
	w.executionClient = emptyProjectHost{&journalHost{hub: control.NewHub("one", 32), epoch: "one"}}
	if r := w.webSay("/sessions"); r.Status != "done" || strings.TrimSpace(r.Text) != "This project has no conversation yet." {
		t.Errorf("answered %+v", r)
	}
}
