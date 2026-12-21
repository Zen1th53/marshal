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

// A waiting hand-in line is posted only while it is still true of the task:
// the same state and hand-in, and for a merge refusal the hand-in it refused.
func TestDelayedHandInNoticesBindToTheirHandIn(t *testing.T) {
	post := func(line chatResultLine, task marshal.Task) string {
		w := &Workspace{}
		line.run, line.task, line.at = "run", "a", time.Now()
		task.PlanTaskID = "a"
		w.state.Marshal = &MarshalPanel{RunID: "run", run: marshal.Run{Tasks: []marshal.Task{task}}}
		w.chatResults.waiting = []chatResultLine{line}
		w.postChatResults(t.Context())
		return w.chatResultShown()
	}
	note := chatResultLine{state: marshal.HandedIn, commit: "c1", text: "Task a is handed in, but its build left a note. Merge it with /marshal merge a only if you accept that."}
	// The line was queued with the check outcome the hand-in had then.
	note.check = marshal.Task{PlanTaskID: "a", State: marshal.HandedIn, ResultCommit: "c1"}.CheckLine()
	if got := post(note, marshal.Task{State: marshal.Merged, ResultCommit: "c1"}); got != "" {
		t.Errorf("merge instruction posted after the owner merged: %s", got)
	}
	if got := post(note, marshal.Task{State: marshal.HandedIn, ResultCommit: "c2"}); got != "" {
		t.Errorf("merge instruction posted for a replaced hand-in: %s", got)
	}
	if got := post(note, marshal.Task{State: marshal.HandedIn, ResultCommit: "c1"}); !strings.Contains(got, "merge a") {
		t.Errorf("a true hand-in line was dropped: %q", got)
	}
	refusal := chatResultLine{failed: true, refused: true, commit: "c1", text: "a was not merged: its check failed."}
	if got := post(refusal, marshal.Task{State: marshal.HandedIn, ResultCommit: "c2"}); got != "" {
		t.Errorf("merge refusal posted for a later hand-in: %s", got)
	}
	if got := post(refusal, marshal.Task{State: marshal.HandedIn, ResultCommit: "c1"}); !strings.Contains(got, "not merged") {
		t.Errorf("a merge refusal of the standing hand-in was dropped: %q", got)
	}
}
