//go:build !governed

package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// The owner takes over a worker that has ended, through the host as a window
// asks for it: its provider goes on with the worker's own conversation, in the
// worker's own folder, and no worker starts there until the owner ends it.
func TestTakeOverOfAWorkerThroughTheHost(t *testing.T) {
	hostTestHome(t)
	m, first, _ := manualParallelFixture(t)
	if reply, err := m.stage("build", first); err != nil {
		t.Fatalf("%s: %v", reply, err)
	}
	root := m.r.ProjectRoot()
	folder := filepath.Join(m.service.Worktrees, taskArtifactID(m.runID, m.task(first)))
	started := time.Now()
	worker := NativeAgentRecord{AttemptID: "ATTEMPT-ended", ID: "task-" + first, Role: "task", RunID: m.runID, TaskID: first, Provider: "claude", Worktree: folder, StartedAt: started}
	if err := SaveWorkerAttempt(root, worker); err != nil {
		t.Fatal(err)
	}
	output := statepath.Path(root, workerOutputDir, workerOutputName(m.runID, first), "9-"+strconv.FormatInt(started.UnixMilli(), 10)+"-x")
	if err := os.MkdirAll(output, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, "stdout.0"), []byte(`{"type":"system","subtype":"init","session_id":"of-the-worker"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 127\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	t.Cleanup(SetHostDriverForTest(func(string) chattransport.DriverFactory { return driver.factory() }))

	host, err := NewExecutionHost(m.r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	operation := func(session string, op control.SessionOperation) control.SessionReply {
		t.Helper()
		reply, err := host.SessionOperation(m.ctx, control.SessionCommand{RequestID: "r-" + uuid.NewString(), ProjectID: m.r.ProjectIdentity(), Session: session, Operation: op})
		if err != nil {
			t.Fatalf("%s: %v", op.Name(), err)
		}
		return reply
	}
	// While the conversation does not open the owner did not work there, and the
	// next worker does not start with what the last one left.
	takeOver := control.NewSession{Provider: "claude", Worker: "ATTEMPT-ended"}
	driver.script.Fail(sessiontest.StepStart, sessiontest.Refuse)
	if _, err := host.SessionOperation(m.ctx, control.SessionCommand{RequestID: "r-refused", ProjectID: m.r.ProjectIdentity(), Operation: takeOver}); err == nil {
		t.Fatal("the conversation opened although its provider refused")
	}
	if work := m.task(first).OwnerWork; work != nil {
		t.Errorf("a folder counts as the owner's work: %+v", work)
	}
	reply := operation("", takeOver)
	if work := m.task(first).OwnerWork; work == nil || len(work.Folders) != 1 || realDir(work.Folders[0].Path) != realDir(folder) {
		t.Errorf("the folder of the conversation is not kept: %+v", work)
	}
	// A second take-over is refused and leaves the record of the first.
	if _, err := host.SessionOperation(m.ctx, control.SessionCommand{RequestID: "r-again", ProjectID: m.r.ProjectIdentity(), Operation: takeOver}); err == nil {
		t.Error("the same conversation opened twice")
	}
	if work := m.task(first).OwnerWork; work == nil || len(work.Folders) != 1 {
		t.Errorf("a failed second take-over took the first one's record: %+v", work)
	}
	id := string(reply.Session.Session)
	got, err := host.EarlierConversation(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.ProviderSession != "of-the-worker" || got.Role != HostRoleSession {
		t.Errorf("the conversation is %+v", got)
	}
	again, err := host.Sessions().StartAgain(got)
	if err != nil || realDir(again.Session.Dir) != realDir(folder) {
		t.Errorf("it works in %q, %v; want %q", again.Session.Dir, err, folder)
	}
	if _, err := m.stage("build", first); err == nil {
		t.Error("a worker started where the owner works")
	}
	operation(id, control.EndSession{})
	if reply, err := m.stage("build", first); err != nil {
		t.Errorf("after the end: %s, %v", reply, err)
	}
}
