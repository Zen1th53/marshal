package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Each task keeps the reason of its own newest build, also when two end in the
// same second, and a build that ended well leaves no old reason.
func TestFailedBuildReasonBelongsToItsTaskAndNewestBuild(t *testing.T) {
	now := time.Date(2026, 12, 5, 21, 39, 0, 0, time.UTC)
	ended := func(request, task, outcome string) marshal.ManualAttempt {
		return marshal.ManualAttempt{RequestID: request, RunID: "R-1", TaskID: task, Stage: "build", Phase: "collecting worker result", Started: now, Finished: now, Outcome: outcome}
	}
	review := ended("review", "order-1", marshal.ManualFailed)
	review.Stage = "review"
	saved := map[string]string{
		"one": "order-1 build failed: the first reason", "two": "order-2 build failed: the second reason", "review": "synthetic review failure",
	}
	for name, c := range map[string]struct {
		state    marshal.TaskState
		attempts []marshal.ManualAttempt // newest first
		want     map[string]string
	}{
		"two in one second": {marshal.Queued, []marshal.ManualAttempt{ended("two", "order-2", marshal.ManualFailed), ended("one", "order-1", marshal.ManualFailed)},
			map[string]string{"order-1": "the first reason", "order-2": "the second reason"}},
		"returned after a good build": {marshal.Returned, []marshal.ManualAttempt{ended("good", "order-1", "completed"), ended("one", "order-1", marshal.ManualFailed)}, nil},
		"a review came after it":      {marshal.Queued, []marshal.ManualAttempt{review, ended("one", "order-1", marshal.ManualFailed)}, map[string]string{"order-1": "the first reason"}},
		"handed in since":             {marshal.HandedIn, []marshal.ManualAttempt{ended("one", "order-1", marshal.ManualFailed)}, nil},
		"no saved reason":             {marshal.Queued, []marshal.ManualAttempt{ended("older", "order-1", marshal.ManualFailed)}, nil},
	} {
		run := marshal.Run{State: marshal.Approved, Tasks: []marshal.Task{{PlanTaskID: "order-1", State: c.state}, {PlanTaskID: "order-2", State: c.state}}}
		got := failedBuilds(run, c.attempts, saved)
		if len(got) != len(c.want) {
			t.Errorf("%s: %+v, want %v", name, got, c.want)
		}
		for task, reason := range c.want {
			if got[task].reason != reason || got[task].task != task || !got[task].failed {
				t.Errorf("%s: %s has %+v, want %q", name, task, got[task], reason)
			}
		}
	}
}
