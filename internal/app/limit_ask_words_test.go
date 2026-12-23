package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The stopped step says what has no limit left, that nothing was moved, and
// offers a move only when something else can take the step.
func TestWordsOfAStepStoppedByALimit(t *testing.T) {
	for _, tc := range []struct {
		ask  marshal.LimitAsk
		want string
	}{
		{marshal.LimitAsk{Stage: "build", From: "codex", To: "claude"},
			"Codex has no limit left. Nothing was moved: the build of T1 waits for the owner, who can move it to Claude, wait for the reset or stop it on the Board."},
		{marshal.LimitAsk{Stage: "build.skip-tests", From: "codex"},
			"Codex has no limit left. Nothing was moved: the build of T1 waits for the owner, who can wait for the reset or stop it on the Board."},
		{marshal.LimitAsk{Stage: "review", From: "agy", FromModel: "model-a", To: "agy", ToModel: "model-b"},
			"Antigravity has no limit left for model-a. Nothing was moved: the review of T1 waits for the owner, who can move it to model-b on Antigravity, wait for the reset or stop it on the Board."},
		{marshal.LimitAsk{Stage: "check", From: "claude", To: "codex"},
			"Claude has no limit left. Nothing was moved: the final check waits for the owner, who can move it to Codex, wait for the reset or stop it on the Board."},
	} {
		if got := (&LimitAskError{Ask: tc.ask, Task: "T1"}).Error(); got != tc.want {
			t.Errorf("%+v says\n%s\nwant\n%s", tc.ask, got, tc.want)
		}
	}
	line := ModelMovedActivity("agy", "model-a", "model-b", "plan")
	if line != "Antigravity has no limit left for model-a: the plan moved to model-b." || strings.Contains(line, "@") {
		t.Errorf("Activity says %q", line)
	}
}
