package tui

import (
	"strings"
	"testing"
)

// When nothing else waits, From you says calmly that saved rules wait for
// the owner's confirmation, instead of "nothing"; an urgent ask still comes
// first.
func TestFromYouNamesRulesWaitingForConfirmation(t *testing.T) {
	line, calm := fromYou(flowIn{memoryAwaiting: 2})
	if !calm || line != "nothing urgent · 2 saved rules wait for your confirmation (3, then a)" {
		t.Fatalf("From you: %q calm=%v", line, calm)
	}
	if line, _ := fromYou(flowIn{}); line != "nothing" {
		t.Fatalf("From you with nothing waiting: %q", line)
	}
	if line, _ := fromYou(flowIn{memoryAwaiting: 1, chatPrompt: "Answer the Marshal"}); strings.Contains(line, "saved rule") {
		t.Fatalf("the memory line hid an urgent ask: %q", line)
	}
}
