package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// /marshal plan <text> typed before any goal existed left "planning failed:
// goal contract not found" and "Planning blocked" on Home for good, beside
// the goal and plan made afterwards.
func TestPlanningFailedForNoGoalClearsOnceAGoalExists(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.state.Marshal = &MarshalPanel{RunID: "RUN-1", State: marshal.Drafting, Note: "planning failed: " + model.ErrGoalNotFound.Error()}
	if in := w.flowInputs(); !in.hasRun || in.plannerError == "" {
		t.Fatalf("with no goal the failure is shown: run %v error %q", in.hasRun, in.plannerError)
	}
	w.state.Goal = model.GoalContract{ID: "goal", DesiredOutcome: "Add TruncateMiddle"}
	in := w.flowInputs()
	if in.hasRun || in.plannerError != "" || !in.goalGiven {
		t.Fatalf("stale planning failure kept beside the goal: run %v error %q goal %v", in.hasRun, in.plannerError, in.goalGiven)
	}
	// Any other planning failure stays.
	w.state.Marshal.Note = "planning failed: provider exited"
	if in := w.flowInputs(); !in.hasRun || !strings.Contains(in.plannerError, "provider exited") {
		t.Fatalf("a real planning failure was hidden: %q", in.plannerError)
	}
}

func TestMarshalPlanWithoutGoalSaysWhatToDo(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-2"
	m.mu.Unlock()
	w.setMarshalPanel(&MarshalPanel{RunID: "RUN-2", State: marshal.Drafting, Note: "preparing and drafting a plan…"})
	w.marshalPlanningFailed(m, "RUN-2", "", errors.New("start planning: "+model.ErrGoalNotFound.Error()))
	if p := w.marshalPanel(); p != nil {
		t.Fatalf("a no-goal planning run left a panel: %+v", p)
	}
	w.mu.RLock()
	answer, isErr := w.answer, w.answerIsError
	w.mu.RUnlock()
	if answer != marshalPlanNeedsGoal || isErr || !strings.Contains(answer, "/goal <sentence>") {
		t.Fatalf("answer %q (error %v)", answer, isErr)
	}
}
