package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Home names chat orders only in the edition whose chat takes them.
func TestHomeChatLineFitsTheEdition(t *testing.T) {
	b := homeRunning()
	b.Top.WorkMode, b.Top.ChooseWorkMode, b.NowLine.ChatAsked = "manual", false, false
	home := strings.Join(strings.Fields(StripANSI(strings.Join(renderHome(boardVisual{}, b, homePrimary{}, 200, 60), " "))), " ")
	orders := strings.Contains(home, "Say “Review order-12")
	if orders != marshal.ManualSafeguardsOptional || !orders && !strings.Contains(home, "You give the orders yourself: type /marshal build <task>") {
		t.Fatalf("Home:\n%s", home)
	}
}

// An edition that drops a task only through an amended plan says so, instead
// of treating the order as a new goal.
func TestDropNamesTheWayThisEditionHas(t *testing.T) {
	_, w := settingsWorkspace(t)
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	_, err := w.ExecuteCommand(t.Context(), "/marshal drop order-1")
	if err == nil {
		t.Fatal("a drop without a run was accepted")
	}
	if !marshal.ManualSafeguardsOptional && err.Error() != app.DropNeedsAmendedPlan {
		t.Fatalf("drop = %v", err)
	}
}
