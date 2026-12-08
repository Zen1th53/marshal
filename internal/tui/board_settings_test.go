package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/permission"
)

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
