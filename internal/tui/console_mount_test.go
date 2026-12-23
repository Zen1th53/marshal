package tui

import (
	"context"
	"testing"
)

// mountPanelConsole opens the Console of w as actor sees it.
func mountPanelConsole(t *testing.T, w *Workspace, actor string) *consoleStatus {
	t.Helper()
	// The owner attaches as in production, without a named actor.
	ctx := t.Context()
	if actor != "owner" {
		ctx = context.WithValue(ctx, settingsActorKey{}, actor)
	}
	consoleViewCommand(t, w, ctx, "/view console")
	w.frameLinesFull(120, 40)
	c := w.consoleMount
	if c == nil || c.actor != actor || c.keys {
		t.Fatal("wrong Console attachment")
	}
	return c
}
