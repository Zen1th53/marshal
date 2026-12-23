package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// hostRunClient is the host's own client: it tells of one run.
type hostRunClient struct {
	control.Client
	hub   *control.Hub
	state control.MarshalExecutionState
}

func (c *hostRunClient) Subscribe(ctx context.Context, from control.Cursor) (control.Subscription, error) {
	return c.hub.Subscribe(ctx, from)
}

func (c *hostRunClient) Snapshot(context.Context, control.Query) (control.Snapshot, error) {
	return control.Snapshot{MarshalExecution: c.state}, nil
}

// Another terminal began a build. The host hears of it through its events and
// has no service of its own for it. The Board it shows names the worker, also
// after the next event.
func TestBuildOfAnotherTerminalNamesItsWorker(t *testing.T) {
	const runID = "RUN-other-terminal"
	w, rt := receiptTestWorkspace(t, "other-terminal")
	run := marshal.Run{State: marshal.Dispatching, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "order-1", Worker: "claude", State: marshal.Dispatched}}}
	seedMarshalRunForReceiptTest(t, w, runID, run)
	m := w.marshalSession()
	m.mu.Lock()
	m.service, m.runID, m.provider = nil, "", ""
	m.mu.Unlock()
	mark := &manualBuildMark{runID: runID, task: "order-1", provider: "claude", started: time.Now()}
	w.manualBuildsMu.Lock()
	w.manualBuilds = map[*manualBuildMark]struct{}{mark: {}}
	w.manualBuildsMu.Unlock()
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	w.executionHost = host
	client := &hostRunClient{hub: control.NewHub("one", 32), state: control.MarshalExecutionState{RunID: runID, Provider: "claude", Run: run, Running: true}}

	w.watchExecutionClient(client)
	for n := range 3 {
		w.setMarshalPanel(nil)
		client.hub.Publish(runID, int64(n+1))
		waitUntil(t, "the Board", func() bool { return w.marshalPanel() != nil })
		if p := w.marshalPanel(); p.RunID != runID || len(p.Board.Lanes) != 1 || p.Board.Lanes[0].TaskID != "order-1" {
			t.Fatalf("after event %d the Board has no worker: %+v", n+1, p)
		}
	}
}
