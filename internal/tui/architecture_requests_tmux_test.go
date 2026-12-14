//go:build linux && !governed

package tui

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestUnansweredArchitectureRequestAtTmuxPrompt(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	t.Run("Auto", func(t *testing.T) {
		out := unansweredArchitectureRequestAtTmuxPrompt(t, marshal.WorkModeAuto)
		if strings.Count(out, "got:") != 2 || !strings.Contains(out, "still waiting for your answer") || !strings.Contains(out, "marshal_architecture_request_answer") {
			t.Fatalf("expected the initial request and one reminder in the chat:\n%s", out)
		}
	})
	t.Run("Manual", func(t *testing.T) {
		out := unansweredArchitectureRequestAtTmuxPrompt(t, marshal.WorkModeManual)
		if strings.Count(out, "got:") != 1 || !strings.Contains(out, "got:What does this do?") || !strings.Contains(out, "fixture-request with marshal_architecture_request_answer") {
			t.Fatalf("expected the owner's request once in the chat:\n%s", out)
		}
		// Issue #559: the Manual pane shows which parts and connections are meant.
		for _, want := range []string{"Comment from the architecture page about: Adapter contract, Rule catalog, adapter reads catalog"} {
			if !strings.Contains(out, want) {
				t.Fatalf("the Manual chat pane lacks the selection %q:\n%s", want, out)
			}
		}
	})
}

func unansweredArchitectureRequestAtTmuxPrompt(t *testing.T, mode marshal.WorkMode) string {
	t.Helper()
	_, rt := realControlWorkspace(t, "SESSION-review-tmux")
	w := realTmuxWorkspace(t, rt.ProjectRoot())
	w.runtime = rt
	t.Cleanup(w.Close)
	setWorkModeQuietly(t, w, mode)
	pane := fakeChatPane(t, w)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	_, err := w.forwardArchitectureRequest(ctx, app.ArchitectureRequest{ID: "fixture-request", Type: "comment", Revision: "1", Text: "What does this do?",
		About: []string{"Adapter contract", "Rule catalog", "adapter reads catalog"}})
	if !errors.Is(err, errArchitectureRequestUnanswered) || ctx.Err() != nil {
		t.Fatalf("review request did not finish unanswered: %v", err)
	}
	out, err := tmux.CapturePaneJoined(ctx, pane)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
