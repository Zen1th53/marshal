package tui

import "testing"

func TestPlainChatNamedReviewer(t *testing.T) {
	steps := parseChatOrder("Review order-1 with Codex")
	if len(steps) != 1 || steps[0].stage != "review" || steps[0].name != "order-1" || steps[0].reviewer != "codex" {
		t.Fatalf("named review = %+v", steps)
	}
	for _, text := range []string{"review it with Codex", "do not review order-1 with Codex", "review order-1 with unknown", "review order-1 with Codex if ready"} {
		if got := parseChatOrder(text); len(got) != 0 {
			t.Errorf("unexpected local order for %q: %+v", text, got)
		}
	}
}
