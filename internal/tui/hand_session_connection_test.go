package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// The head of the owner's conversation says how it reaches the provider.
func TestOwnConversationNamesItsConnection(t *testing.T) {
	s := &handSession{facts: &control.SessionFacts{Connection: "ACP 2.17.0", Model: control.Choices{Current: "gpt-5.5"}, Mode: control.Choices{Current: "read-only"}}}
	if got := s.choicesLocked(); got != "ACP 2.17.0, gpt-5.5, read-only" {
		t.Errorf("the head has %q", got)
	}
}
