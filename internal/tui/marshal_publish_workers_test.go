package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The host follows a run without a service of its own when another terminal
// began it. What it publishes for the Web and the terminals names the worker
// all the same, so nobody reads that nothing runs.
func TestPublishedBoardNamesTheWorkerWithoutAService(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "publish-workers")
	const runID = "RUN-publish-workers"
	run := marshal.Run{State: marshal.Dispatching, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "order-1", Worker: "claude", State: marshal.Dispatched}}}
	seedMarshalRunForReceiptTest(t, w, runID, run)
	m := w.marshalSession()
	m.mu.Lock()
	m.service = nil
	m.mu.Unlock()
	mark := &manualBuildMark{runID: runID, task: "order-1", provider: "claude", started: time.Now()}
	w.manualBuildsMu.Lock()
	w.manualBuilds = map[*manualBuildMark]struct{}{mark: {}}
	w.manualBuildsMu.Unlock()

	w.marshalPublish(m, runID, newMarshalPanel(runID, "claude", run, ""))

	p := w.marshalPanel()
	if p == nil || len(p.Board.Workers) != 1 || p.Board.Workers[0].TaskID != "order-1" {
		t.Fatalf("published Board without its worker: %+v", p)
	}
}
