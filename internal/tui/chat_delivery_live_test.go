package tui

import (
	"testing"
)

// claudeLiveBox is the Claude Code v2.1.329 input box as captured live: a
// resumed transcript, the input between two rules, and the footer rows.
func claudeLiveBox(content string) string {
	return "  I'm stopping here and not writing a plan draft.\n\n" +
		"✻ Cogitated for 22s · done 6:59 PM\n" +
		"                                                    188968 tokens\n" +
		"──────────────────────────────────────────────────────────────\n" +
		"❯ " + content + "\n" +
		"──────────────────────────────────────────────────────────────\n" +
		"  [operator@dev-workstation]-[~/marshal-work]\n" +
		"  ⏵⏵ don't ask on (shift+tab to cycle)\n"
}

// Only a bare placeholder is adopted: anything the owner typed, alone or
// beside a placeholder, is never submitted.
func TestAdoptOrphanPasteNeverTakesOwnerText(t *testing.T) {
	t.Cleanup(func() { forgetOwnPaste("%1") })
	d := composerDialectFor("claude")
	for _, typed := range []string{"fix the review page", "[Pasted text #1] and also this", "please see [Pasted text #1]", ""} {
		forgetOwnPaste("%1")
		if _, ok := adoptOrphanPaste(d, "%1", claudeLiveBox(typed)); ok {
			t.Fatalf("owner input adopted: %q", typed)
		}
	}
	// With a record of a different paste of ours, another placeholder is the
	// owner's own paste and is not adopted.
	rememberOwnPaste("%1", "ours", "[Pasted text #1]")
	if _, ok := adoptOrphanPaste(d, "%1", claudeLiveBox("[Pasted text #2]")); ok {
		t.Fatal("owner's paste adopted beside a recorded one")
	}
}

// chatComposer reads the live capture's input box.
func TestChatComposerReadsLiveClaudeBox(t *testing.T) {
	content, ok := chatComposer(claudeLiveBox("[Pasted text #1]"))
	if !ok || content != "[Pasted text #1]" {
		t.Fatalf("composer = %q, %v", content, ok)
	}
	if !composerDialectFor("claude").collapsedPaste(content) {
		t.Fatal("live placeholder not recognised")
	}
	if chatBusyNearPrompt(claudeLiveBox("[Pasted text #1]")) {
		t.Fatal("idle live frame read as busy")
	}
}
