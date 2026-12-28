package marshal

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/settings"
)

// A choice that is told slowly can come after the message it was made for. The conversation
// after that one does not begin with it.
func TestALateChoiceIsNotForTheConversationAfter(t *testing.T) {
	var next nextNew
	m := conversation.Message{Engine: "claude", Model: "haiku"}
	begun := next.already()
	next.forget() // the message went out
	next.keep(m, settings.Start{}, begun)
	if kept, is := next.now(settings.Start{}); is {
		t.Fatalf("kept for the next one: %+v", kept)
	}
	next.keep(m, settings.Start{}, next.already())
	if kept, is := next.now(settings.Start{}); !is || kept.Model != "haiku" {
		t.Fatalf("not kept: %+v", kept)
	}
}
