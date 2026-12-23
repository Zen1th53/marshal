//go:build !governed

package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// takeOverByOwner opens a conversation of the owner's own on a task of the run.
func (m manualParallelRun) takeOverByOwner(task string) (end func()) {
	m.t.Helper()
	host, err := NewExecutionHost(m.r)
	if err != nil {
		m.t.Fatal(err)
	}
	sessions, err := newHostSessions(m.ctx, host)
	if err != nil {
		m.t.Fatal(err)
	}
	m.t.Cleanup(func() { _ = errors.Join(sessions.stop(), sessions.close()) })
	if _, err := sessions.Open(m.ctx, HostSessionStart{ID: "own", Provider: "claude", Driver: newHostChatDriver(chattransport.Capabilities{}).factory(),
		Work: m.service.taskFolderOf(m.runID, m.task(task))}); err != nil {
		m.t.Fatal(err)
	}
	return func() {
		if err := sessions.CloseSession("own"); err != nil {
			m.t.Fatal(err)
		}
	}
}

// While the owner has taken a task over, neither a retry nor another build of its
// hand-in starts a worker there. Both work again when he has ended.
func TestTakenOverTaskIsNotBuiltAgain(t *testing.T) {
	m, first, second := manualParallelFixture(t)
	if reply, err := m.stage("build", first); err != nil {
		t.Fatalf("%s: %v", reply, err)
	}
	before := m.task(first)
	end := m.takeOverByOwner(first)
	refused := func(what string, err error) {
		t.Helper()
		if admission, ok := errors.AsType[*DispatchAdmissionError](err); !ok || admission.Admission.Code != AdmissionOwnerConversation || !strings.Contains(err.Error(), "You have taken over "+first) {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("a retry", m.service.RetryTask(m.ctx, m.runID, first, false))
	_, err := m.stage("build", first)
	refused("another build", err)
	if now := m.task(first); now.State != marshal.HandedIn || now.ResultCommit != before.ResultCommit || now.Branch != before.Branch {
		t.Errorf("the hand-in changed: %+v", now)
	}
	if reply, err := m.stage("build", second); err != nil {
		t.Errorf("another task was held: %s, %v", reply, err)
	}
	end()
	if reply, err := m.stage("build", first); err != nil {
		t.Errorf("after the end: %s, %v", reply, err)
	}
}
