//go:build linux

package tui

import (
	"os/exec"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/processgroup"
)

// recordedWorker starts a process and records it as the worker of task.
func recordedWorker(t *testing.T, root, task string) (app.NativeAgentRecord, <-chan struct{}) {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-ended })
	ref, err := processgroup.Identify(cmd)
	if err != nil {
		t.Fatal(err)
	}
	record := app.NativeAgentRecord{AttemptID: "ATTEMPT-synthetic-" + task, Role: "task", TaskID: task, RunID: "RUN-1", Provider: "claude", Supervisor: ref, StartedAt: time.Now()}
	if err := app.SaveWorkerAttempt(root, record); err != nil {
		t.Fatal(err)
	}
	return record, ended
}

func workerGone(done <-chan struct{}, wait time.Duration) bool {
	select {
	case <-done:
		return true
	case <-time.After(wait):
		return false
	}
}

// Stop ends every worker whose recorded process is proven to run, and nothing
// else: not a program that got a finished worker's process ID, and not the
// Marshal chat.
func TestStopEndsRecordedWorkersByIdentity(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-stop-recorded")
	tr := openQuietChat(w, "claude")
	t.Cleanup(w.stopNativeChat)
	root := rt.ProjectRoot()
	_, first := recordedWorker(t, root, "T01")
	_, second := recordedWorker(t, root, "T02")
	stranger, untouched := recordedWorker(t, root, "T03")
	stranger.Supervisor.Start = "0"
	if err := app.SaveWorkerAttempt(root, stranger); err != nil {
		t.Fatal(err)
	}
	if got := w.liveWorkers(); len(got) != 2 || got[0].TaskID != "T01" || got[1].TaskID != "T02" {
		t.Fatalf("live workers: %+v", got)
	}
	if w.guardWatching() {
		t.Fatal("the guard watches while workers may write")
	}
	out, err := w.ExecuteCommand(t.Context(), "/stop all")
	if err != nil || out != stopWorkAnswer {
		t.Fatalf("Stop: %q, %v", out, err)
	}
	if !workerGone(first, 5*time.Second) || !workerGone(second, 5*time.Second) {
		t.Fatal("a worker still runs after Stop")
	}
	if workerGone(untouched, 100*time.Millisecond) {
		t.Fatal("Stop ended a process that is not a worker's")
	}
	if tr.isClosed() || !w.nativeChatActive() {
		t.Fatal("Stop closed the Marshal chat")
	}
	if len(w.liveWorkers()) != 0 || !w.guardWatching() {
		t.Fatal("stopped workers still count")
	}
}

// A terminal attached to another Marshal sees the workers and leaves them to
// the Marshal that runs them.
func TestAttachedTerminalSignalsNoWorker(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-stop-attached")
	_, done := recordedWorker(t, rt.ProjectRoot(), "T01")
	w.executionClient = struct{ control.Client }{}
	t.Cleanup(func() { w.executionClient = nil })
	workers := w.liveWorkers()
	if len(workers) != 1 || w.stopsWorkers() {
		t.Fatalf("workers %+v, may stop %v", workers, w.stopsWorkers())
	}
	if err := w.stopWorkers(t.Context(), workers); err != nil {
		t.Fatal(err)
	}
	if workerGone(done, 100*time.Millisecond) {
		t.Fatal("an attached terminal ended a worker")
	}
}
