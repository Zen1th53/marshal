package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
)

func TestRecoveredConversationLines(t *testing.T) {
	began := []app.HostConversation{{ID: "a", Provider: "claude", Title: "Fix the parser"}, {ID: "b", Provider: "codex"}}
	own := fmt.Errorf("conversation m: %w", errMarshalOpensItself)
	if lines := recoveredConversationLines(nil, errors.Join(own)); len(lines) != 0 {
		t.Fatalf("the Marshal's own conversation is no news: %q", lines)
	}
	lines := recoveredConversationLines(began, errors.Join(own, errors.New("conversation b: signed out")))
	if len(lines) != 2 || !strings.Contains(lines[0], `"Fix the parser"`) || strings.Contains(lines[0], "Codex") ||
		!strings.Contains(lines[1], "signed out") || strings.Contains(lines[1], "conversation m") {
		t.Fatalf("lines: %q", lines)
	}
}
