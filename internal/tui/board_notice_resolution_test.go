package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestDelayedChatNoticesAfterRecoveryAndMerge(t *testing.T) {
	for _, line := range []chatResultLine{{failed: true}, {failed: true, refused: true}, {built: true, state: marshal.HandedIn}, {inActivity: true}} {
		w := &Workspace{}
		line.run, line.task, line.text, line.at = "run", "a", "stale", time.Now()
		w.state.Marshal = &MarshalPanel{RunID: line.run, run: marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "a", State: marshal.Merged}}}}
		w.chatResults.waiting = []chatResultLine{line}
		w.postChatResults(t.Context())
		if got := w.chatResultShown(); got != "" {
			t.Errorf("posted resolved notice %+v: %s", line, got)
		}
	}
}

func TestFinalCheckRefusalKeepsDeliveryChoiceVisible(t *testing.T) {
	run := marshal.Run{State: marshal.AwaitingUser, Settings: marshal.DefaultSettings(), FinalFixRound: marshal.FinalFixLimit,
		Pause: &marshal.Pause{Code: marshal.CodeVerificationFailed, ResumeState: marshal.Verifying, RefusedPoints: []string{strings.Repeat("missing browser evidence ", 20)}}}
	run.Settings.WorkMode = marshal.WorkModeAuto
	line, ok := fromYou(flowIn{hasRun: true, run: run})
	if ok || line != "Final check refused · Deliver anyway / Stop" {
		t.Fatalf("From you: %q, clear=%v", line, ok)
	}
	run.FinalFixRound = 0
	if line, _ := fromYou(flowIn{hasRun: true, run: run}); !strings.Contains(line, marshal.FinalFixOrder) || strings.Contains(line, "Deliver anyway") {
		t.Fatalf("repairable refusal: %q", line)
	}
}
