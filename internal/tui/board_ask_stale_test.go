package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func panelOf(state marshal.RunState, tasks ...marshal.TaskState) *MarshalPanel {
	run := marshal.Run{State: state}
	for _, s := range tasks {
		run.Tasks = append(run.Tasks, marshal.Task{State: s})
	}
	return &MarshalPanel{RunID: "R1", State: state, run: run}
}

// A "your turn" ask does not outlive its question: the run closing, leaving
// its pause or merging a task takes the card off the Board.
func TestAskIsClearedWhenTheRunMovesOn(t *testing.T) {
	for name, tc := range map[string]struct{ prev, cur *MarshalPanel }{
		"closed":         {panelOf(marshal.AwaitingUser), panelOf(marshal.Closed)},
		"left the pause": {panelOf(marshal.AwaitingUser), panelOf(marshal.Dispatching)},
		"task merged":    {panelOf(marshal.Dispatching, marshal.Dispatched), panelOf(marshal.Dispatching, marshal.Merged)},
	} {
		t.Run(name, func(t *testing.T) {
			w := &Workspace{}
			w.ask.card = &askCard{Question: "The required review must come from a different provider"}
			w.clearMootAsk(tc.prev, tc.cur)
			if w.currentAsk() != nil {
				t.Fatal("the stale ask stayed on the Board")
			}
		})
	}
	w := &Workspace{}
	w.ask.card = &askCard{Question: "still open"}
	w.clearMootAsk(panelOf(marshal.Dispatching, marshal.Dispatched), panelOf(marshal.Dispatching, marshal.Dispatched))
	if w.currentAsk() == nil {
		t.Fatal("an ask the run has not moved past was cleared")
	}
}

func TestContextChangedDraftRefusalIsNotShownAsARefusal(t *testing.T) {
	got := draftRefusalActivity("REQUIRED_CONTEXT_CHANGED (project_context_native_planning_extreme.go:143)")
	if strings.HasPrefix(got, draftRefusalPrefix) || strings.Contains(got, "REQUIRED_CONTEXT") {
		t.Fatalf("activity = %q", got)
	}
}

func TestRecoveredAutoRunContinuesByItself(t *testing.T) {
	auto := marshal.Run{State: marshal.Dispatching, Settings: marshal.DefaultSettings()}
	auto.Settings.WorkMode = marshal.WorkModeAuto
	if !recoveredRunContinues(auto) {
		t.Fatal("an Auto run that was executing is not continued")
	}
	paused := auto
	paused.State, paused.Pause = marshal.AwaitingUser, &marshal.Pause{Code: marshal.CodeExecutionPaused}
	if recoveredRunContinues(paused) {
		t.Fatal("a paused run was continued")
	}
	manual := auto
	manual.Settings.WorkMode = marshal.WorkModeManual
	if recoveredRunContinues(manual) {
		t.Fatal("a Manual run started by itself")
	}
}
