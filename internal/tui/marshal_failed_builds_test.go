package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// A window that did not see the build end reads its saved reason.
func TestFailedBuildIsKnownAfterARestart(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct{ outcome, phase, saved, from, row string }{
		"failed": {marshal.ManualFailed, "collecting worker result", "order-1 build failed: the worker stopped without changes",
			"order-1 build failed: the worker stopped without changes", "order-1 build failed: the worker stopped"},
		"timed out": {marshal.ManualTimedOut, "collecting worker result", (&app.ManualBuildTimeoutError{TaskID: "order-1", Limit: time.Minute}).Error(),
			"order-1 reached its build limit of 1m and was stopped: build it again", "build ended without a result: Task order-1 reached"},
		"never started": {marshal.ManualFailed, marshal.ManualStarting, "synthetic refusal", "order-1 is ready to build", ""},
	} {
		w := &Workspace{}
		in, run := manualIdleFlow(w, marshal.Queued)
		ended := marshal.ManualAttempt{RequestID: "one", RunID: "R-1", TaskID: "order-1", Stage: "build", Phase: c.phase, Started: now, Finished: now, Outcome: c.outcome}
		in.v.failedBuilds = failedBuilds(run, []marshal.ManualAttempt{ended}, map[string]string{"one": c.saved})
		w.applyManualFlow(&in)
		if from, _ := fromYou(in); !strings.HasPrefix(from, c.from) {
			t.Errorf("%s: from you = %q", name, from)
		}
		if row := flowTasks(in)[0]; row.Waiting == nil || !strings.Contains(row.Waiting.Label, c.row) {
			t.Errorf("%s: task row waits %+v", name, row.Waiting)
		}
		again := marshal.ManualAttempt{RequestID: "two", RunID: "R-1", TaskID: "order-1", Stage: "build", Started: now}
		if got := failedBuilds(run, []marshal.ManualAttempt{again, ended}, map[string]string{"one": c.saved}); len(got) != 0 {
			t.Errorf("%s: a build ordered again still reads as failed: %+v", name, got)
		}
	}
}
