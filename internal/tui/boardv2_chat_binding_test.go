//go:build !governed

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

func TestChatHeaderWhilePlannerHoldsLeaseLock(t *testing.T) {
	dir := &briefingDir{}
	lease := &proposalMCPLease{id: "launch", provider: "codex", dir: dir, active: true}
	w := &Workspace{
		proposalMCP: proposalMCPState{active: lease},
		tmuxActiveWins: map[string]*activeTmuxAgent{
			"marshal-chat": {role: "marshal-chat", state: "working", provider: "codex", paneID: "%7", briefingDir: dir},
		},
	}
	var board vm.Board
	w.collectV2Chat(&board)
	if !board.Chat.Bound {
		t.Fatal("the working chat should have a valid lease")
	}

	w.proposalMCP.mu.Lock()
	w.collectV2Chat(&board)
	w.proposalMCP.mu.Unlock()
	title, _ := dockStripTitle(dockStripOf(board), true, 0, false)
	if strings.Contains(title, "not bound") || strings.Contains((boardVisual{}).chatLine(board.Chat, time.Now()).text, "not bound") {
		t.Fatal("lease lock contention appeared as an unbound chat")
	}

	w.proposalMCP.active = nil
	w.collectV2Chat(&board)
	title, _ = dockStripTitle(dockStripOf(board), true, 0, false)
	if !strings.Contains(title, "not bound") {
		t.Fatalf("missing binding was hidden: %q", title)
	}
}
