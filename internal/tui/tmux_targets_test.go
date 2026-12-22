package tui

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/tmux"
)

// Without TMUX_PANE this terminal's pane is unknown: asking the shared server
// for "the current pane" named the pane of whichever client was active last,
// another project's Board among them.
func TestCurrentPaneNeedsTmuxPane(t *testing.T) {
	t.Setenv("TMUX_PANE", "")
	if pane, err := tmux.CurrentPaneID(context.Background()); err == nil || pane != "" {
		t.Fatalf("CurrentPaneID without TMUX_PANE = %q, %v", pane, err)
	}
}
