package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Work that is merged into the run and waits for its delivery stays the
// session's run when the owner asks to continue.
func TestContinueLeavesAFinishedRunInPlace(t *testing.T) {
	_, w, ctx := acceptanceWorkspace(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto
	if _, err := w.runtime.Marshal().Store.SetMarshalSettings(ctx, w.runtime.Marshal().ProjectID, settings, 0); err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: "finished", PlanVersion: 1, State: marshal.Verifying, Settings: settings, Tasks: []marshal.Task{{PlanTaskID: "one", State: marshal.Merged}}}
	if _, err := w.store.SetMarshalRun(ctx, w.runtime.Marshal().ProjectID, "RUN-finished", run, 0); err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.runID, m.service = "RUN-finished", w.runtime.Marshal()

	for _, line := range []string{"/marshal continue", "/marshal resume", "continue"} {
		out, err := w.cmd.Handle(ctx, line)
		want := "/marshal close"
		if editionExtreme {
			want = "There is no work stopped here to continue."
		}
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("%s: %q %v", line, out, err)
		}
	}
	m.mu.Lock()
	runID := m.runID
	m.mu.Unlock()
	saved, err := w.store.GetMarshalRun(ctx, w.runtime.Marshal().ProjectID, "RUN-finished")
	if err != nil || runID != "RUN-finished" || saved.Revision != 1 || saved.Value.State != marshal.Verifying {
		t.Fatalf("the finished run changed: session %s, %+v %v", runID, saved, err)
	}
}
