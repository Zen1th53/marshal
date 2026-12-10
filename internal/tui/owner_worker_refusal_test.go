package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
)

// A build refused because the provider the owner chose cannot run is shown
// whole, as a command answer and as a Manual stage refusal: the reason, that
// the task was not moved, and the providers that can run it.
func TestOwnerWorkerRefusalIsShownWithReasonAndChoices(t *testing.T) {
	refusal := &app.OwnerWorkerError{Task: "order-1", Provider: "agy", Reason: "has no limit left for gemini-4-neon-high", Choices: []string{"codex", "claude"}}
	wrapped := fmt.Errorf("rebuild of order-1 did not start: %w", refusal)
	shown := manualPlainError(wrapped)
	if shown == nil {
		t.Fatal("the refusal was dropped")
	}
	for name, text := range map[string]string{
		"command":      plainCommandError("/marshal build order-1", wrapped),
		"manual stage": shown.Error(),
	} {
		for _, want := range []string{"You gave task order-1 to agy, and agy has no limit left for gemini-4-neon-high.", "MARSHAL did not move it.", "/marshal reassign order-1 codex", "also usable: claude"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s answer %q lacks %q", name, text, want)
			}
		}
		if strings.Contains(text, "tui-errors.log") || strings.Contains(text, "didn't work") {
			t.Fatalf("%s answer %q hides the refusal behind the log", name, text)
		}
	}
}
