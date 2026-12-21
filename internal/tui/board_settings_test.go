package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
)

func TestBoardPaintUsesCachedSettingsUntilRefresh(t *testing.T) {
	st, w := settingsWorkspace(t)
	w.refreshBoardSettings(t.Context())

	project := w.settingsProjectLocked()
	settings, err := st.GetMarshalSettings(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.WorkMode = marshal.WorkModeManual
	if _, err := st.SetMarshalSettings(t.Context(), project, settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}

	if top := w.boardV2().Top; top.WorkMode != "auto" || !top.ChooseWorkMode {
		t.Fatalf("board read work mode before refresh: %+v", top)
	}
	w.refreshBoardSettings(t.Context())
	if top := w.boardV2().Top; top.WorkMode != "manual" || top.ChooseWorkMode {
		t.Fatalf("board did not pick up refreshed work mode: %+v", top)
	}
}

func TestStaleModePromptConsumesManualKey(t *testing.T) {
	st, w := settingsWorkspace(t)
	w.refreshBoardSettings(t.Context())
	if w.boardWorkModeChosen() {
		t.Fatal("expected the first-start prompt")
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto
	if _, err := st.SetMarshalSettings(t.Context(), w.settingsProjectLocked(), settings, 0); err != nil {
		t.Fatal(err)
	}
	if !w.handleWorkModeKey(KeyEvent{Type: KeyRune, Rune: 'm'}) {
		t.Fatal("m fell through to the picker while the Manual hint was visible")
	}
	if top := w.boardV2().Top; top.ChooseWorkMode || top.WorkMode != "auto" {
		t.Fatalf("did not refresh the saved choice: %+v", top)
	}
	if w.handleWorkModeKey(KeyEvent{Type: KeyRune, Rune: 'm'}) {
		t.Fatal("m should reach the picker after the prompt closes")
	}
}

func TestBoardInboxPaintUsesPublishedApprovalState(t *testing.T) {
	_, w := settingsWorkspace(t)
	manager := w.runtime.Execution().Engine().ApprovalManager()
	expired, err := manager.RequestApproval(execution.ApprovalRequest{
		RunID: "run", TaskID: "task", OperationType: "TASK_EXECUTE",
		Now: time.Date(2020, 12, 1, 12, 0, 0, 0, time.UTC), TTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := permission.Request{Kind: "marshal-command", Object: "/marshal approve-task " + expired.ApprovalID, RunID: "run"}
	w.permissions.inbox = []permission.Request{req}
	if items := w.boardInbox(); len(items) != 1 {
		t.Fatalf("paint tried to refresh the approval: %+v", items)
	}
	before, err := manager.GetApproval(expired.ApprovalID)
	if err != nil || before.Status != execution.ApprovalRequested {
		t.Fatalf("paint wrote the approval: %+v %v", before, err)
	}
	w.refreshInboxApprovals(t.Context())
	if items := w.boardInbox(); len(items) != 0 {
		t.Fatalf("expired approval remains visible: %+v", items)
	}
	after, err := manager.GetApproval(expired.ApprovalID)
	if err != nil || after.Status != execution.ApprovalExpired {
		t.Fatalf("refresh did not settle the approval: %+v %v", after, err)
	}
}
