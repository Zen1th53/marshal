//go:build !governed

package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Dropping the task that a run in Auto waits for lets the rest go on, under the
// owner who dropped it.
func TestRunGoesOnAfterADroppedTask(t *testing.T) {
	const runID = "RUN-drop"
	w, rt := receiptTestWorkspace(t, "drop")
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto
	seedMarshalRunForReceiptTest(t, w, runID, marshal.Run{PlanID: "plan", PlanVersion: 1, State: marshal.Dispatching, Settings: settings,
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Queued}, {PlanTaskID: "extra", State: marshal.Queued}}})
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	client := &authorityClient{owner: make(chan bool, 1), byItself: make(chan bool, 1)}
	w.executionHost, w.executionClient = host, client
	reply, err := w.manualRunCommand(t.Context(), "drop", []string{"extra"})
	if err != nil {
		t.Fatalf("drop = %q, %v", reply, err)
	}
	select {
	case owner := <-client.owner:
		if !owner || <-client.byItself {
			t.Fatal("the run goes on without the owner who dropped the task")
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("the run did not go on after %q: %+v", reply, w.noteList())
	}
}
