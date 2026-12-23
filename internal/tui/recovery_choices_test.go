package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestConsoleModeBetweenGoals(t *testing.T) {
	st, w := settingsWorkspace(t)
	w.chooseWorkMode(t.Context(), "manual")
	for _, want := range []string{"auto", "manual"} {
		w.consoleSwitchMode(t.Context())
		if got := w.boardV2().Top.WorkMode; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	goal := model.GoalContract{ID: "goal", SessionID: w.sessionID, ProjectID: w.runtime.ProjectIdentity(), DesiredOutcome: "Document the project", Risk: model.R1, AuthoritySource: "owner"}
	if err := st.SaveGoalContract(t.Context(), goal, 0); err != nil {
		t.Fatal(err)
	}
	w.consoleSwitchMode(t.Context())
	if got := w.GetUIState().LastOutput; !strings.Contains(got, "Finish or close it") || w.boardV2().Top.WorkMode != "manual" {
		t.Fatalf("mode lock: %s", got)
	}
}

func TestInterruptedRunContinueButton(t *testing.T) {
	w := &Workspace{executionClient: &mutationClient{}}
	run := marshal.Run{State: marshal.Dispatching, Settings: marshal.Settings{WorkMode: marshal.WorkModeAuto}, Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Dispatched}}}
	p := newMarshalPanel("R-1", "codex", run, "")
	z, ok := w.v2PauseFrom(time.Now(), p, w.stopVisual(p))
	if !ok || z.card.Actions[0].Label != "Continue" || !strings.Contains(z.card.Will, "build") {
		t.Fatalf("%+v", z.card)
	}
}

func TestStoppedDeliveryKeepBranchButton(t *testing.T) {
	w := &Workspace{}
	run := marshal.Run{State: marshal.Verifying, Settings: marshal.Settings{WorkMode: marshal.WorkModeAuto}}
	p := newMarshalPanel("R-1", "codex", run, "")
	p.Stopped, p.Note = true, knownCloseStopPrefix+"Delivery needs an accepted architecture."
	z, ok := w.v2PauseFrom(time.Now(), p, w.stopVisual(p))
	if !ok || !slices.ContainsFunc(z.card.Actions, func(k vm.Key) bool {
		return webboard.PauseOp(k.Key) == "pause/keep" && strings.Contains(k.Label, "branch")
	}) {
		t.Fatalf("%+v", z.card)
	}
}

func TestUnreadableResetChoices(t *testing.T) {
	d := workerLimitDecision(limitQuestion{run: "run", task: "task", ask: marshal.LimitAsk{ID: "again", Stage: "build", From: "codex", Unreadable: true}}, time.Now())
	options := decisionChoices(d)
	if len(options) != 3 || options[0].ID != workerLimitRetry || options[1].ID != workerLimitWait || options[2].ID != workerLimitStop {
		t.Fatalf("reset choices: %+v", options)
	}
}

func TestRecoveryChoiceClosesWithoutDelivering(t *testing.T) {
	w, ctx := closeTestWorkspace(t)
	const id = "RUN-blocked"
	closeTestRun(t, w, ctx, id, marshal.Verifying)
	run := closeTestState(t, w, ctx, id)
	run.Settings.WorkMode = marshal.WorkModeAuto
	p := newMarshalPanel(id, "codex", run, "")
	p.Stopped, p.Note = true, knownCloseStopPrefix+"Delivery needs an accepted architecture."
	w.setMarshalPanel(p)
	z, ok := w.v2PauseFrom(time.Now(), p, w.stopVisual(p))
	if !ok || !w.runPauseAction("pause/keep", z) {
		t.Fatal("missing close action")
	}
	if got := closeTestState(t, w, ctx, id); got.State != marshal.Closed || got.DeliveryKind != "not_delivered" {
		t.Fatalf("state %s, delivery %s, answer %s", got.State, got.DeliveryKind, w.answer)
	}
}
