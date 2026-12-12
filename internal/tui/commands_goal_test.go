package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestWebGoalCommandsWriteCanonicalRevisions(t *testing.T) {
	t.Run("auto", func(t *testing.T) { testWebGoalCommands(t, false) })
	t.Run("manual", func(t *testing.T) { testWebGoalCommands(t, true) })
}

func testWebGoalCommands(t *testing.T, manual bool) {
	t.Helper()
	w, rt := receiptTestWorkspace(t, "web-goal")
	if manual {
		enableManualPlanningForTest(t, w)
	}
	send := func(line string) string {
		t.Helper()
		action := webboard.Action{Kind: "say", Card: webboard.CardID(webboard.FromBoard(w.webBoardFrame())), Text: line}
		result := w.webBoardAct(t.Context(), action)
		if result.Status != "done" {
			t.Fatalf("%s: %+v", line, result)
		}
		return result.Text
	}
	current := func() model.GoalContract {
		t.Helper()
		goal, err := rt.Store().GetActiveGoalContract(t.Context(), w.sessionID)
		if err != nil {
			t.Fatal(err)
		}
		return goal
	}

	send("/goal create Ship offline exports")
	send("/goal edit Ship offline CSV exports")
	send("/goal add-constraint Keep the current CSV format")
	goal := current()
	if goal.Revision != 3 || goal.DesiredOutcome != "Ship offline CSV exports" || len(goal.Constraints) != 1 ||
		goal.Constraints[0].Text != "Keep the current CSV format" {
		t.Fatalf("edited goal: %+v", goal)
	}
	send("/goal rm-constraint " + goal.Constraints[0].ID)
	if got := current(); got.Revision != 4 || len(got.Constraints) != 0 {
		t.Fatalf("goal after constraint removal: %+v", got)
	}
	send("/goal cancel Work no longer needed")
	if got := current(); got.Confirmation == model.ConfirmationCancelled {
		t.Fatal("the goal was cancelled before confirmation")
	}
	send("/goal edit Ship JSON")
	send("/goal cancel confirm")
	if got := current(); got.Confirmation == model.ConfirmationCancelled {
		t.Fatal("an intervening edit did not invalidate confirmation")
	}
	send("/goal cancel Work no longer needed")
	send("/goal cancel confirm")
	if got := current(); got.Confirmation != model.ConfirmationCancelled {
		t.Fatalf("confirmed cancellation: %+v", got)
	}
}
