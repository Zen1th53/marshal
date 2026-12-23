//go:build linux

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// Two questions for the same command whose IDs differ only after the 80th
// character: each needs a card of its own.
func TestQuestionsWithLongIDsHaveTheirOwnCards(t *testing.T) {
	chatSide, _, _, _ := twoSurfaces(t)
	for _, end := range []string{"-1", "-2"} {
		chatSide.routeChatAsk(chattransport.PermissionAsk{ID: "ask-" + strings.Repeat("long", 20) + end, Provider: "claude", ToolName: "Bash", Summary: "git status --short"})
	}
	chatSide.chat.mu.Lock()
	kept := len(chatSide.chat.asks)
	chatSide.chat.mu.Unlock()
	if cards := len(chatSide.boardInbox()); cards != 2 || kept != 2 {
		t.Fatalf("%d cards and %d kept questions for two questions", cards, kept)
	}
}
