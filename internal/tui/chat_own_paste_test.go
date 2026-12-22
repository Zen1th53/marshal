package tui

import (
	"os"
	"testing"
)

func readFrame(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A dim suggestion in an empty Claude input is not the owner's text: the
// delivery sees an idle prompt, and awaiting a paste keeps waiting over it.
func TestDimSuggestionIsNotOwnerText(t *testing.T) {
	sugg := readFrame(t, "mac_frame_suggestion.txt")
	if !composerClear(composerDialectFor("claude"), sugg) || !chatPromptIdle(sugg) {
		t.Fatal("a dim suggestion was read as owner text")
	}
	text := "Start from main, land on main"
	drawn := readFrame(t, "mac_frame.txt")
	if composerClear(composerDialectFor("claude"), drawn) || !ownChatComposer(drawn, text) {
		t.Fatal("the pasted answer was not read as ours")
	}
}
