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
	_, rt := realControlWorkspace(t, "SESSION-review-tmux")
	w := realTmuxWorkspace(t, rt.ProjectRoot())
	w.runtime = rt
	t.Cleanup(w.Close)
	setWorkModeQuietly(t, w, marshal.WorkModeAuto)
	pane := fakeChatPane(t, w)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	_, err := w.forwardArchitectureRequest(ctx, app.ArchitectureRequest{ID: "fixture-request", Type: "comment", Revision: "1", Text: "What does this do?"})
	if !errors.Is(err, errArchitectureRequestUnanswered) || ctx.Err() != nil {
		t.Fatalf("review request did not stop at the second prompt: %v", err)
	}
	out, err := tmux.CapturePaneJoined(ctx, pane)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, "got:") != 2 || !strings.Contains(out, "still waiting for your answer") || !strings.Contains(out, "marshal_architecture_request_answer") {
		t.Fatalf("expected the initial request and one reminder in the chat:\n%s", out)
	}
}
