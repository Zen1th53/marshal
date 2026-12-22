package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
)

type agentRecord = app.NativeAgentRecord

func agentRecordPath(root, pane string) string { return app.NativeAgentRecordPath(root, pane) }
func loadAgentRecord(root, pane string) (agentRecord, error) {
	return app.LoadNativeAgentRecord(root, pane)
}

// workerRuns reports whether the recorded worker is proved to run: a process ID
// alone can belong to another program by now.
func workerRuns(record agentRecord) bool {
	if record.Supervisor.PID <= 0 || record.Supervisor.Start == "" {
		return false
	}
	runs, err := processgroup.RunningReference(record.Supervisor)
	return err == nil && runs
}

// workerMayRun is false only when the worker is proved to be gone.
func workerMayRun(record agentRecord) bool {
	runs, err := processgroup.RunningReference(record.Supervisor)
	return err != nil || runs
}

// stopWorker stops one running worker: through the transport that started it,
// or by the proven identity of a process an earlier Marshal started.
func (w *Workspace) stopWorker(id string) error {
	if found, err := w.workerTransport().StopTask(context.Background(), id); found {
		return err
	}
	l := &w.workerList
	l.mu.Lock()
	record, ok := l.survivors[id]
	l.mu.Unlock()
	if !ok {
		return nil // it has ended
	}
	return driver.StopRecovered(record.Supervisor)
}

// The driver's result is kept on disk, so that a replacement workspace can
// finish observing a session. A closed terminal says nothing about it.
func agentOutcomePath(root, id string) string         { return app.NativeAgentOutcomePath(root, id) }
func agentCompletion(root, id string) func(int) error { return app.NativeAgentCompletion(root, id) }
func resetAgentOutcome(root, id string) error         { return app.ResetNativeAgentOutcome(root, id) }
