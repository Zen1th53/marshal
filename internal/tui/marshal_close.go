package tui

import (
	"context"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// marshalStopForClose is the stop cause when the owner closes a run whose
// execution only waited for the owner: the run closes right after.
const marshalStopForClose = "close"

// closeConfirmWindow is how long a first /marshal close, answered with what
// the run waits for, arms the second one that closes without delivering.
const closeConfirmWindow = 10 * time.Minute

// closeStopWait bounds how long a confirmed close waits for the execution
// it stopped to let go of the run.
var closeStopWait = 20 * time.Second

// runOwnerWait is the owner decision the run's execution waits for; tests
// stand in for an execution held at the Accept.
var runOwnerWait = func(s *app.MarshalService, runID string) app.OwnerWait { return s.OwnerWait(runID) }

// closeAgainLine is the second half of the answer to a /marshal close that
// found the run waiting for the owner.
const closeAgainLine = " To close without delivering, type /marshal close again."

// armClose records a /marshal close of runID answered with the owner wait.
// It reports whether an earlier one is still armed: this one confirms it.
func (m *marshalSession) armClose(runID string, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closeArmRunID == runID && !m.closeArmAt.IsZero() && now.Sub(m.closeArmAt) <= closeConfirmWindow {
		m.closeArmRunID, m.closeArmAt = "", time.Time{}
		return true
	}
	m.closeArmRunID, m.closeArmAt = runID, now
	return false
}

func (m *marshalSession) disarmClose() {
	m.mu.Lock()
	m.closeArmRunID, m.closeArmAt = "", time.Time{}
	m.mu.Unlock()
}

// marshalCloseTriage answers /marshal close whenever the run is not simply
// ready to deliver: there is nothing to close, the run waits for the owner,
// a worker builds, or the run was stopped. done is false when the ordinary
// close (verify and deliver, or close a paused run) goes ahead.
func (w *Workspace) marshalCloseTriage(ctx context.Context, m *marshalSession, service *app.MarshalService, runID, provider string) (string, bool, error) {
	record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, runID)
	if err != nil {
		return "", false, nil
	}
	run := record.Value
	switch run.State {
	case marshal.Closed:
		if older, _, open := w.olderOpenRun(ctx, service, runID); open && false {
			reply, err := w.closeOlderRun(ctx, m, service, older, runID)
			return reply, true, err
		}
		m.disarmClose()
		if w.nextGoalStarted() {
			// The last run is closed and the owner's next goal is being
			// settled: that goal has nothing to close yet.
			return w.nothingStartedLine(), true, nil
		}
		return "Nothing to close: the last run is already closed.", true, nil
	case marshal.Drafting:
		m.disarmClose()
		if run.AmendmentPendingResume && false {
			// Work was already done: only its changed plan is not approved.
			if err := m.busyErrorIfBusy("close"); err != nil {
				return "", true, err
			}
			reply, err := w.marshalCloseUndelivered(ctx, m, service, runID, provider)
			if c := w.currentChange(); err == nil && c != nil && c.runID == runID {
				w.releaseChange()
			}
			return reply, true, err
		}
		return w.nothingStartedLine(), true, nil
	}
	if w.executionClient != nil {
		// The execution host decides; its refusal reaches the panel.
		return "", false, nil
	}
	if blocker := m.currentBlocker(); blocker != nil {
		if wait := runOwnerWait(service, runID); wait.Waiting() {
			if !m.armClose(runID, time.Now()) {
				return wait.Line() + closeAgainLine, true, nil
			}
			reply, err := w.closeWaitingRun(ctx, m, service, runID, provider)
			return reply, true, err
		}
		m.disarmClose()
		if m.pausedFor(runID) {
			return "The run is paused by you. To close it without delivering: /stop, then /marshal close.", true, nil
		}
		if what := buildingTask(run, blocker); what != "" {
			return "A worker is building " + what + ". To close the run now: /stop, then /marshal close; it closes without delivering.", true, nil
		}
		what := strings.TrimSpace(blocker.Title)
		if what == "" {
			what = "working on the run"
		}
		return "Marshal is busy: " + lowerFirst(what) + ". Wait for it to finish, then type /marshal close again.", true, nil
	}
	m.disarmClose()
	if run.State != marshal.Verifying && app.StoppedRunState(run.State) {
		// Nothing drives the run any more: the owner stopped it (or Marshal
		// did). It cannot be verified as it is, so close means close it
		// without delivering.
		reply, err := w.marshalCloseUndelivered(ctx, m, service, runID, provider)
		return reply, true, err
	}
	return "", false, nil
}

// closeWaitingRun ends an execution that only waits for the owner and closes
// its run without delivering.
func (w *Workspace) closeWaitingRun(ctx context.Context, m *marshalSession, service *app.MarshalService, runID, provider string) (string, error) {
	m.mu.Lock()
	cancel := m.cancel
	if cancel != nil && m.stopCause == "" {
		m.stopCause = marshalStopForClose
		m.storeStopSource(marshalStopForClose)
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	deadline := time.Now().Add(closeStopWait)
	for m.currentBlocker() != nil || service.ActiveExecution(runID) != "" {
		if time.Now().After(deadline) {
			return "The run is still letting go; type /marshal close again in a moment.", nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	return w.marshalCloseUndelivered(ctx, m, service, runID, provider)
}

// nothingStartedLine answers /marshal close for a goal whose work has not
// started. Only where the owner approves the plan does it point at that key;
// in Auto the Marshal approves its own plan, so the line says only that
// nothing started.
func (w *Workspace) nothingStartedLine() string {
	if w.manualModeSeen.Load() || ownerPlanGate {
		return "Nothing to close yet: no work has started. When the plan is ready, approve it with y on the Board."
	}
	return "Nothing to close yet: no work has started for this goal."
}

// buildingTask names what a worker builds while blocker runs ("task X"),
// "" when the running step is not a build.
func buildingTask(run marshal.Run, blocker *marshal.OperationHolder) string {
	if blocker != nil && blocker.Kind == "dispatch" && blocker.TaskID != "" {
		return "task " + blocker.TaskID
	}
	if id := firstTaskInState(run, marshal.Dispatched); id != "" {
		return "task " + id
	}
	if blocker != nil && blocker.Kind == "dispatch" {
		return "a task"
	}
	return ""
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
