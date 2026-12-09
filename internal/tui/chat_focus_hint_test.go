package tui

import (
	"slices"
	"strings"
	"testing"
)

// A /marshal command typed in the chat pane is noticed from the input box, and
// the Board says where such commands run.
func TestTypedMarshalCommandInChat(t *testing.T) {
	for input, want := range map[string]bool{
		"/marshal build T1": true, "  /marshal ": true, "/marshal": true,
		"/marshalling": false, "marshal build": false, "hello /marshal": false, "": false,
	} {
		if got := typedMarshalCommand(input); got != want {
			t.Errorf("typedMarshalCommand(%q) = %v", input, got)
		}
	}
	v := boardVisual{chatKeys: true, chatSlash: true}
	if note := v.slashNote("-"); !strings.Contains(note, "/marshal commands run on the Board") {
		t.Errorf("note = %q", note)
	}
	if note := (boardVisual{chatKeys: true}).slashNote("-"); note != "" {
		t.Errorf("note without a typed command = %q", note)
	}
}

// The Marshal chat starts without Claude Code's dimmed prompt suggestion.
func TestMarshalChatStartsWithoutPromptSuggestion(t *testing.T) {
	cmd := marshalChatCommand("claude", nil)
	if !slices.Contains(cmd, "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=false") || cmd[len(cmd)-1] != "claude" {
		t.Fatalf("chat command = %q", cmd)
	}
}
