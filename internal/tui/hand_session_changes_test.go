package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// The host puts the changes of a request below its line, one line each.
func TestHandCardShowsTheChanges(t *testing.T) {
	s := &handSession{id: "own", name: "Codex", asks: []control.PermissionRequest{{ID: "edit", Tool: "edit",
		Summary: "/project/a.go (also: changes)\n one\n-two\n+2" + control.Text(strings.Repeat("\n+more", 30))}}}
	rows, _ := s.cardLocked(60, chat.Style{Dim: func(s string) string { return s }, Accent: func(s string) string { return s }})
	card := strings.Join(rows, "\n")
	keys := strings.Index(card, "y allow once")
	if !strings.Contains(card, "a.go") || keys < 0 || strings.Index(card, "\n -two\n +2\n") < keys {
		t.Errorf("the card:\n%s", card)
	}
	if len(rows) > handCardLines+2 || !strings.HasSuffix(card, "…") {
		t.Errorf("%d rows:\n%s", len(rows), card)
	}
}
