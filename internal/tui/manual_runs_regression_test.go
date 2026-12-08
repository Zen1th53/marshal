package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

func TestManualReturnedTaskWaitsForBuild(t *testing.T) {
	in := flowIn{hasRun: true}
	in.v.board.Tasks = []boardmodel.TaskRow{{ID: "order-1", State: boardmodel.TaskRework, Returns: 1}}
	rows := flowTasks(in)
	if len(rows) != 1 || rows[0].State != "waiting" {
		t.Fatalf("returned task rows = %+v", rows)
	}
}

func TestManualCodexRestartReissuesPlannerBriefing(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("default-edition Manual Codex launch")
	}
	b := chatBinding{Provider: "codex", SessionID: "old-conversation", Confinement: chatFree}
	if id, _ := b.sessionFor("codex", marshalChatPolicy{ManualFree: true}); id != "" {
		t.Fatalf("resume %q would reuse Codex's existing developer message", id)
	}
	protocol, err := constitution.ManualPlanningProtocol()
	if err != nil {
		t.Fatal(err)
	}
	b.Args = []string{"-c", "developer_instructions=" + protocol}
	if id, _ := b.sessionFor("codex", marshalChatPolicy{ManualFree: true}); id != b.SessionID {
		t.Fatalf("current Manual conversation was not resumed: %q", id)
	}
}

func TestManualBoardOffersReturnOnAcceptedTask(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	run := marshal.Run{State: marshal.Reviewing, Settings: settings, Tasks: []marshal.Task{{PlanTaskID: "order-1", State: marshal.Accepted}}}
	w.setMarshalPanel(newMarshalPanel("RUN-order", "", run, ""))
	for _, action := range boardPaletteActions(w) {
		if strings.HasPrefix(action.ID, "manual.return/") {
			w.runPaletteAction(t.Context(), action)
			if w.composer.Text() != "/marshal return order-1 " {
				t.Fatalf("return action composer = %q", w.composer.Text())
			}
			return
		}
	}
	t.Fatal("the Board has no return action for accepted work")
}
