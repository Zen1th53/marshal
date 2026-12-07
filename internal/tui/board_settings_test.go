package tui

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/permission"
)

type blockedBoardSettingsReader struct {
	ControlAuthority
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *blockedBoardSettingsReader) PersistedEntitlementRequest(context.Context) (cloud.RequestObservation, bool, error) {
	r.once.Do(func() { close(r.started) })
	<-r.release
	return cloud.RequestObservation{State: "pending"}, true, nil
}

func TestBoardPaintUsesCachedSettingsWhileRefreshIsBlocked(t *testing.T) {
	_, w := settingsWorkspace(t)
	reader := &blockedBoardSettingsReader{started: make(chan struct{}), release: make(chan struct{})}
	w.mu.Lock()
	w.controlOverride = &ControlSource{Authority: reader}
	w.mu.Unlock()
	refreshed := make(chan struct{})
	go func() {
		defer close(refreshed)
		w.refreshBoardSettings(t.Context())
	}()
	defer func() {
		close(reader.release)
		<-refreshed
	}()

	select {
	case <-reader.started:
	case <-time.After(time.Second):
		t.Fatal("settings refresh did not start")
	}
	built := make(chan vm.Board, 1)
	go func() { built <- w.boardV2() }()
	select {
	case b := <-built:
		if !b.Top.ChooseWorkMode || b.Top.WorkMode != "auto" || b.Mode.RequestStatus != "unknown" {
			t.Fatalf("cached frame settings: top=%+v mode=%+v", b.Top, b.Mode)
		}
	case <-time.After(time.Second):
		t.Fatal("board paint waited for settings I/O")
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
