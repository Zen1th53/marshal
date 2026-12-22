package tui

import "testing"

func TestOwnChatComposerWrapped(t *testing.T) {
	if !ownChatComposer("❯ Decision request long\n  description\n\nfooter", "Decision request long description") {
		t.Fatal("wrapped message rejected")
	}
	for _, frame := range []string{"❯ yDecision request", "❯ Decision request y", "❯ Decision request\n  owner draft\n", "❯ [Pasted text #1 +3 lines]"} {
		if ownChatComposer(frame, "Decision request") {
			t.Fatalf("unverified input accepted: %q", frame)
		}
	}
}
