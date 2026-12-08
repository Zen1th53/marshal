package tui

import (
	"strings"
	"testing"
	"time"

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
	send("/budget set calls=4 duration=20m")
	if got := current().BudgetLimits; got == nil || got.MaxModelCalls != 4 || got.MaxDuration != 20*time.Minute {
		t.Fatalf("browser budget change: %+v", got)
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

func TestGoalLimitsPreserveOtherDimensionsWhenEdited(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "goal-limits")
	run := func(line string) string {
		t.Helper()
		text, err := w.ExecuteCommand(t.Context(), line)
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		return text
	}
	run("/goal create Ship offline exports")
	run("/budget set calls=3 duration=30m")
	run("/budget set calls=5")
	run("/budget set tokens=10")
	run("/budget set cost=1 handoffs=2 reserve=1")
	goal, err := rt.Store().GetActiveGoalContract(t.Context(), w.sessionID)
	if err != nil || goal.Revision != 5 || goal.BudgetLimits == nil || goal.BudgetLimits.MaxModelCalls != 5 ||
		goal.BudgetLimits.MaxDuration != 30*time.Minute || goal.BudgetLimits.MaxTotalTokens == nil || *goal.BudgetLimits.MaxTotalTokens != 10 ||
		goal.BudgetLimits.MaxCostUSD == nil || *goal.BudgetLimits.MaxCostUSD != 1 || goal.BudgetLimits.MaxHandoffs != 2 || goal.BudgetLimits.VerificationReserveCalls != 1 {
		t.Fatalf("budget revision: %+v, %v", goal, err)
	}
	if text := run("/budget"); !strings.Contains(text, "model calls 5, wall time 30m0s") ||
		!strings.Contains(text, "BUDGET CONSUMED") || !strings.Contains(text, "Tokens: 10.") {
		t.Fatalf("budget readback: %s", text)
	}
	run("/budget clear")
	goal, err = rt.Store().GetActiveGoalContract(t.Context(), w.sessionID)
	if err != nil || goal.Revision != 6 || goal.BudgetLimits != nil {
		t.Fatalf("cleared budget: %+v, %v", goal, err)
	}
}
