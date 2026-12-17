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
	note := v.chatKeysNote("-")
	if !strings.Contains(note, "Enter runs the /marshal line on the Board") || strings.Contains(note, "keys go to the chat") || len(note) > 78 {
		t.Errorf("note = %q", note)
	}
	if line, _ := v.footerSpans(80); strings.Contains(line, "…") || !strings.Contains(line, "Enter runs the /marshal line on the Board") {
		t.Errorf("footer = %q", line)
	}
	if note := (boardVisual{chatKeys: true}).chatKeysNote("-"); note != "keys go to the chat - F11 for the Board" {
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
