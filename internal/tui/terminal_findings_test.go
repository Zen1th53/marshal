package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

func TestTerminalFindingPlanningRefusals(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "finding-refusal")
	enableManualPlanningForTest(t, w)
	_, err := w.ExecuteCommand(t.Context(), "/marshal architecture")
	w.recordCommandResult("/marshal architecture", "", err)
	if got := w.boardAnswerText(); !strings.Contains(got, "goal") || !strings.Contains(got, "/marshal plan") {
		t.Errorf("architecture command answer = %q", got)
	}
	w.openArchitectureReview()
	if got := w.boardAnswerText(); !strings.Contains(got, "goal") || !strings.Contains(got, "/marshal plan") {
		t.Errorf("architecture key answer = %q", got)
	}
	if _, err := w.manualPlanningCommand(t.Context(), "goal", "Document the API", nil); err != nil {
		t.Fatal(err)
	}
	_, err = w.ExecuteCommand(t.Context(), "/marshal plan Another outcome")
	w.recordCommandResult("/marshal plan Another outcome", "", err)
	if got := w.boardAnswerText(); !strings.Contains(got, "active goal") || !strings.Contains(got, "/goal edit") {
		t.Errorf("active-goal refusal = %q", got)
	}
}

func TestTerminalFindingArchitectureDraftHint(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true)}
	if got := strings.Join(v.archRender(archPaint{Snap: archSnapshot{Loaded: true}}, 60, 5), "\n"); !strings.Contains(got, "/marshal architecture") {
		t.Fatalf("architecture draft hint missing from view: %q", got)
	}
}

func TestTerminalFindingManualAcceptIsIdle(t *testing.T) {
	w := &Workspace{}
	w.manualModeSeen.Store(true)
	w.state.Goal = model.GoalContract{ID: "goal", DesiredOutcome: "Document the API"}
	w.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true, Accepted: true}}
	w.planning.Store(true)
	if got := flowDoing(w.flowInputs()); strings.Contains(got, "planning the tasks") || !strings.Contains(got, "next step is yours") {
		t.Errorf("post-accept Manual stage = %q", got)
	}
	if !w.stopManualAttemptKey(KeyEvent{Type: KeyRune, Rune: 'X'}) || w.planning.Load() {
		t.Error("Shift+X did not clear the idle planning stage")
	}
}

func TestTerminalFindingArchitectureRequestIsNotGoal(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "finding-intake")
	enableManualPlanningForTest(t, w)
	manualTestModel(t, w)
	for _, stage := range []string{"chat:architecture", "architecture"} {
		_, err := w.manualPlanningCommand(t.Context(), stage, "Make the architecture", nil)
		if err == nil || !strings.Contains(err.Error(), "/marshal plan") {
			t.Errorf("%s request refusal = %v", stage, err)
		}
	}
	if goal, err := w.manualGoal(t.Context()); !errors.Is(err, model.ErrGoalNotFound) {
		t.Fatalf("architecture request saved a goal: %+v (%v)", goal, err)
	}
}

func TestTerminalFindingManualCompletion(t *testing.T) {
	in := flowIn{hasRun: true, run: marshal.Run{State: marshal.Closed, DeliveryKind: "manual_unverified", TargetRef: "refs/heads/main"}}
	in.v.board.Tasks = []boardmodel.TaskRow{{State: boardmodel.TaskMerged}}
	now := flowNowLine(in)
	got := now.Work + " " + now.FromYou
	for _, want := range []string{"1 of 1", "main", "final check", "Run the approved checks"} {
		if !strings.Contains(got, want) {
			t.Errorf("completion %q lacks %q", got, want)
		}
	}
}
