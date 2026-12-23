package tui

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// A new chat works under a run that has no record yet. The page still shows the
// finished run, so a task without a run in front of it is that run's task, and
// its worker is found; so is one that is named with its run.
func TestWebFindsTheWorkerOfAFinishedRun(t *testing.T) {
	w := workerWorkspace(t)
	if _, err := app.Bootstrap(t.Context(), w.workDir); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.Open(t.Context(), w.workDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	w.AttachRuntime(runtime, projectid.ID(runtime.ProjectIdentity()))
	d := workerDriver(w, shellWorker("echo done"))
	for _, run := range []string{"RUN-older", "RUN-done"} {
		h, err := d.Launch(t.Context(), workerRequest(t, w, run, "one"))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = d.Wait(t.Context(), h)
	}
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, GoalBinding: "Rate limiting", State: marshal.Closed, Settings: marshal.DefaultSettings()}
	if _, err := runtime.Store().SetMarshalRun(t.Context(), runtime.ProjectID(), "RUN-done", run, 0); err != nil {
		t.Fatal(err)
	}
	w.lastRun.Store(&finishedRun{panel: newMarshalPanel("RUN-done", "claude", run, ""), revision: 1})
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-new-chat"
	m.mu.Unlock()

	source := w.webWorkerOutput()
	for name, runID := range map[string]string{"one": "RUN-done", "RUN-done/one": "RUN-done", "RUN-older/one": "RUN-older"} {
		want, ok := app.NewestWorkerAttempt(w.providerRoot(), runID, "one")
		if !ok {
			t.Fatalf("%s left no worker", runID)
		}
		if worker, attempt, err := source.Newest(t.Context(), name); err != nil || worker != want.ID || attempt != want.AttemptID {
			t.Errorf("%s: %s %s %v, want the worker of %s", name, worker, attempt, err, runID)
		}
	}
	for _, name := range []string{"two", "RUN-new-chat/one"} {
		if _, _, err := source.Newest(t.Context(), name); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("%s: %v, want none", name, err)
		}
	}
}
