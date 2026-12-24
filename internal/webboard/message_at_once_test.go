package webboard

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/store"
)

// The owner's message goes with one press, also while a run is open. A repeated
// request is the same message, and what changes the goal is still asked about.
func TestMessageGoesWithoutConfirmation(t *testing.T) {
	h := newSettingsHarness(t)
	target := Target{Kind: "run", ID: "run"}
	h.s.settings.Load().Source = func() SettingsState {
		return SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{
			{Op: "run/chat.send", Target: target, RunID: "run", AttemptID: "launch"},
			{Op: "run/goal.intake", Target: target, RunID: "run", AttemptID: "goal"},
		}}
	}
	sent := 0
	h.s.sink = func(ctx context.Context, a Action) Result {
		return a.Commit(func() Result {
			sent++
			if err := h.st.StartWebRequest(ctx, *a.Command, a.Command.AttemptID); err != nil {
				t.Error(err)
			}
			_ = h.st.FinishWebRequest(ctx, *a.Command, store.WebReceipt{RequestID: a.Command.RequestID, Status: "applied", Code: "admitted"})
			return Result{Status: "done"}
		})
	}
	caps := h.s.settingsForFrame().Capabilities
	message := actRequest{Action: "cmd", Token: caps[0].Token, Command: Command{RequestID: "00112233445566778899aabbccddeeff",
		Op: "run/chat.send", ProjectID: "project", Target: target, RunID: "run", AttemptID: "launch", Payload: SettingPayload{Text: "go on"}}}
	for range 2 {
		if got := h.send(message, "http://"+h.s.addr); got.Code != 200 {
			t.Fatalf("message without a question: %d %s", got.Code, got.Body.String())
		}
	}
	if sent != 1 {
		t.Fatalf("the message was delivered %d times", sent)
	}
	goal := message
	goal.RequestID, goal.Op, goal.AttemptID, goal.Token = "10112233445566778899aabbccddeeff", "run/goal.intake", "goal", caps[1].Token
	if got := h.send(goal, "http://"+h.s.addr); got.Code != 409 || sent != 1 {
		t.Fatalf("goal details went without a confirmation: %d %s", got.Code, got.Body.String())
	}
}
