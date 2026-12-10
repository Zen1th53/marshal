//go:build governed

package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
)

func TestManualChatStopBuildMatchesBoard(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "governed-chat-stop")
	enableManualPlanningForTest(t, w)
	args, env := []string{"prompt"}, []string{"MARSHAL_TEST=1"}
	gotArgs, gotEnv, dir, err := w.prepareProposalMCP(t.Context(), "codex", w.runtime.ProjectRoot(), args, env, nil)
	if err != nil || dir != nil || !slices.Equal(gotArgs, args) || !slices.Equal(gotEnv, env) {
		t.Fatalf("governed Manual chat unexpectedly attached the private proposal tool: %v", err)
	}
}

func TestManualChatStopRecordsOwnerOrder(t *testing.T) {
	w := &Workspace{}
	w.activateProposalMCP(&activeTmuxAgent{role: "marshal-chat", state: "working"})
	if w.nativeProposalLaunchID() != "" || w.chatLaunchBound("marshal-chat") {
		t.Fatal("governed chat unexpectedly bound a private proposal lease for orders")
	}
}

func TestManualChatStopPlanning(t *testing.T) {
	protocol, err := constitution.ManualPlanningProtocol()
	if err != nil || strings.Contains(protocol, "use stage stop") {
		t.Fatalf("governed Manual protocol changed its stop instructions: %v", err)
	}
}

func TestManualChatStopTaskWithoutBuild(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "governed-stop-idle")
	enableManualPlanningForTest(t, w)
	if !w.stopCommandStopsManualAttempt("/marshal stop order-5") ||
		w.GetUIState().LastOutput != "No Manual step of order-5 is running, so nothing was stopped." {
		t.Fatalf("governed Board answer for an idle task = %q", w.GetUIState().LastOutput)
	}
}
