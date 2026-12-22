package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// workerChanged follows a worker while it runs: h is nil when its process has
// just started.
func (w *Workspace) workerChanged(record app.NativeAgentRecord, h *driver.Handle, cause error) {
	defer w.syncHostTasks()
	if h == nil {
		return
	}
	if _, _, ended := h.Outcome(); !ended {
		if record.Outcome == "waiting" {
			_ = w.deliverEgressAlert(app.EgressAlert{RunID: record.RunID, ParentRunID: record.RunID, TaskID: record.TaskID, Worker: record.Provider, Kind: "task waiting", State: "waiting", Message: "Task " + record.TaskID + " is waiting for your input."})
			return
		}
		w.tmuxMu.Lock()
		delete(w.tmuxDelivered, record.RunID+":"+record.TaskID+":task waiting:Task "+record.TaskID+" is waiting for your input.")
		w.endWaitingAlertLocked(record, record.Outcome)
		w.tmuxMu.Unlock()
		w.updateTmuxStatusLine(w.workers.context())
		return
	}
	state := record.Outcome
	if state == "unavailable" {
		state = "failed" // the provider is marked by the CLI's own failure
	}
	approvalID, waiting := taskHandleApprovalWait(record, h, cause)
	label := fmt.Sprintf("Task %s attempt %d worker", record.TaskID, app.TaskAttempt(h.Request().Task))
	message := label + " exited; its hand-in waits for review."
	switch {
	case waiting:
		state, message = "waiting", taskApprovalNotice(record.TaskID, approvalID)
	case state == "failed":
		message = label + " failed."
	}
	w.tmuxMu.Lock()
	w.endWaitingAlertLocked(record, state)
	w.tmuxMu.Unlock()
	if state == "stopped" {
		return // whoever stopped it knows; what follows for the task is said with its result
	}
	_ = w.deliverEgressAlert(app.EgressAlert{RunID: record.RunID, ParentRunID: record.RunID, TaskID: record.TaskID, Worker: record.Provider, Kind: "worker " + state, State: state, Message: message})
}

// endWaitingAlertLocked turns the worker's "waiting" in the status line into
// its new state. The caller holds tmuxMu.
func (w *Workspace) endWaitingAlertLocked(record app.NativeAgentRecord, state string) {
	for key, value := range w.tmuxAlerts {
		if rest, waiting := strings.CutSuffix(value, ": waiting"); waiting && agentAlertKey(record, key) {
			w.tmuxAlerts[key] = rest + ": " + state
		}
	}
}

// taskExitAnnouncement is what a worker's exit tells the Marshal and the
// status line. An exit never completes a task: a clean exit is a hand-in
// that waits for review, and the task completes only after review and merge.
// The attempt keeps a later attempt's identical exit from being taken as a
// repeat of an earlier one.
func taskExitAnnouncement(taskID string, attempt int, approvalID string, waiting bool, err error, failed bool, authMessage string, failedChecks []string) (state, message string) {
	label := fmt.Sprintf("Task %s attempt %d", taskID, attempt)
	switch {
	case waiting:
		return "waiting", taskApprovalNotice(taskID, approvalID)
	case (err != nil || failed) && authMessage != "":
		return "failed", label + " failed: " + authMessage
	case err != nil:
		return "failed", label + " failed: " + redaction.Private(err.Error())
	case failed:
		return "failed", label + " failed."
	}
	if len(failedChecks) > 0 {
		return "handed_in", label + " handed in. " + strings.Join(failedChecks, ". ") + ". The task is not complete yet."
	}
	return "handed_in", label + " handed in; it waits for review and is not complete yet."
}

// A wait belongs to this exact orchestration handle and
// reported Process 05 identity; a reused task label cannot reclassify a failure.
func taskHandleApprovalWait(r app.NativeAgentRecord, h *driver.Handle, cause error) (string, bool) {
	executionID, taskID, approvalID, waiting := app.MarshalApprovalWaitBinding(cause)
	request := h.Request()
	if !waiting || r.RunID != request.RunID || r.TaskID != request.Task.PlanTaskID || taskID != r.TaskID || r.ExecutionRunID == "" || executionID != r.ExecutionRunID {
		return "", false
	}
	return approvalID, true
}

// Replay durable incidents independently of whether their workers still run.
func (w *Workspace) replayWorkerAlerts(ctx context.Context) {
	if w.runtime != nil {
		alerts, err := w.runtime.EgressNotifications(ctx)
		if err == nil {
			for _, alert := range alerts {
				// Expired and denied refusals are history: /egress still lists
				// them, but replaying them would fill the status line with
				// requests nobody can act on any more.
				if alert.State != "waiting" {
					continue
				}
				_ = w.deliverEgressAlert(alert)
			}
		}
	}
	if w.store == nil {
		return
	}
	history, err := w.store.ListEvents(ctx)
	if err != nil {
		return
	}
	for _, event := range history {
		if event.Type == "HONEYPOT_HIT" {
			taskID, _ := event.Data["task_id"].(string)
			_ = w.deliverEgressAlert(app.EgressAlert{RunID: stringEventData(event.Data, "run_id"), ParentRunID: stringEventData(event.Data, "parent_run_id"), TaskID: taskID, Kind: "honeypot", State: "failed", Message: taskID + ": honeypot hit; task stopped; do not merge"})
		}
	}
}

// agentAlertKey matches only the two identities of this worker.
func agentAlertKey(r app.NativeAgentRecord, key string) bool {
	return (r.TaskID != "" && key == r.RunID+":"+r.TaskID) || (r.CanonicalTaskID != "" && key == r.ExecutionRunID+":"+r.CanonicalTaskID)
}
func stringEventData(data map[string]any, key string) string {
	value, _ := data[key].(string)
	return value
}
