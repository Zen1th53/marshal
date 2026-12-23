package tui

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// failedBuilds are the tasks of run whose newest build failed or reached its
// limit and which wait to be built again. attempts are newest first, reasons go
// by request.
func failedBuilds(run marshal.Run, attempts []marshal.ManualAttempt, reasons map[string]string) map[string]manualRefusal {
	failed := map[string]manualRefusal{}
	for _, task := range run.Tasks {
		if task.State != marshal.Queued && task.State != marshal.Returned && task.State != marshal.Reassigned {
			continue
		}
		i := slices.IndexFunc(attempts, func(a marshal.ManualAttempt) bool { return a.Stage == "build" && a.TaskID == task.PlanTaskID })
		if i < 0 {
			continue
		}
		a := attempts[i]
		// A build that never started is only as true as its moment: the
		// next one looks again.
		if a.Finished.IsZero() || a.Outcome != marshal.ManualFailed && a.Outcome != marshal.ManualTimedOut ||
			strings.HasPrefix(a.Phase, marshal.ManualStarting) || reasons[a.RequestID] == "" {
			continue
		}
		reason, isFailure := strings.CutPrefix(reasons[a.RequestID], task.PlanTaskID+" build failed: ")
		if !isFailure {
			reason = buildEndReason(reason)
		}
		failed[task.PlanTaskID] = manualRefusal{runID: a.RunID, task: task.PlanTaskID, reason: reason, started: true, failed: isFailure, at: a.Finished}
	}
	return failed
}

// buildEndReason is the short reason in the message of a build that had started.
func buildEndReason(message string) string {
	reason := strings.Join(strings.Fields(message), " ")
	if _, detail, ok := strings.Cut(reason, ". The worker said: "); ok {
		return detail
	}
	return reason
}

// buildLimitReached is the first part of the sentence about a build stopped at
// its time limit, "" for any other reason. Home cuts a long line from its
// beginning, where this one says what happened; the task row has all of it.
func buildLimitReached(reason string) string {
	what, _, _ := strings.Cut(reason, "; ")
	if !strings.Contains(what, " reached its build limit of ") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(what, "Task "), ".")
}
