package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

var errManualAttemptFinished = errors.New("This Manual attempt is no longer running.")

func (w *Workspace) manualAttempts(ctx context.Context, runID string) []marshal.ManualAttempt {
	if w.runtime == nil || runID == "" {
		return nil
	}
	attempts, _ := w.store.ManualAttempts(ctx, w.runtime.ProjectID(), runID)
	return attempts
}

func (w *Workspace) collectManualAttempts(b *vm.Board, p *MarshalPanel) {
	if p == nil || p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return
	}
	attempts := w.manualAttempts(w.workers.context(), p.RunID)
	for i := range attempts {
		attempts[i].Phase = w.webSecret(attempts[i].Phase)
		attempts[i].Outcome = w.webSecret(attempts[i].Outcome)
	}
	for i := range b.Tasks {
		t := &b.Tasks[i]
		for _, a := range attempts {
			if a.TaskID == t.ID {
				t.ManualAttempts = append(t.ManualAttempts, a)
			}
		}
	}
	for _, a := range attempts {
		outcome, at := a.Outcome, a.Finished
		if at.IsZero() {
			outcome, at = "running", a.Started
			b.ManualAttemptRunning = true
		}
		label := a.Stage
		if a.TaskID != "" {
			label = a.TaskID + " " + label
		}
		b.Activity = append(b.Activity, vm.Event{
			At: at, Last: at, Kind: "manual", Count: 1, Tone: vm.ToneInfo,
			Text: fmt.Sprintf("%s · %s · %s · started %s · deadline %s",
				label, a.Phase, outcome,
				a.Started.Local().Format("Jan 2 15:04:05"), a.Deadline.Local().Format("Jan 2 15:04:05")),
		})
	}
	slices.SortStableFunc(b.Activity, func(a, b vm.Event) int { return b.Last.Compare(a.Last) })
	b.Activity = b.Activity[:min(len(b.Activity), 32)]
}

func (w *Workspace) stopManualAttempt(ctx context.Context, runID, request string) error {
	if w.executionClient != nil {
		// The remote client applies its own local credential. A co-located
		// host uses the same local-control authority as Manual planning.
		if w.executionHost != nil {
			var err error
			ctx, err = w.manualOwner(ctx)
			if err != nil {
				return err
			}
		}
		id := uuid.NewString()
		receipt, err := w.executionClient.Submit(ctx, control.Command{RequestID: id, IdempotencyKey: id,
			ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: runID,
			Operation: control.MarshalStop{AttemptID: request}})
		if err != nil {
			return err
		}
		if receipt.State != control.Completed {
			return errManualAttemptFinished
		}
		return nil
	}
	if _, err := w.manualOwner(ctx); err != nil {
		return err
	}
	stopped, err := w.runtime.StopManualAttempt(ctx, runID, request)
	if err != nil {
		return err
	}
	if !stopped {
		return errManualAttemptFinished
	}
	return nil
}

func (w *Workspace) runningManualAttempt(ctx context.Context) (marshal.ManualAttempt, bool) {
	if p := w.marshalPanel(); p != nil && p.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		for _, a := range w.manualAttempts(ctx, p.RunID) {
			if a.Finished.IsZero() {
				return a, true
			}
		}
	}
	return marshal.ManualAttempt{}, false
}

func (w *Workspace) stopManualAttemptKey(event KeyEvent) bool {
	if event.Type != KeyRune || event.Rune != 'X' {
		return false
	}
	a, ok := w.runningManualAttempt(w.workers.context())
	if !ok {
		if w.manualModeSeen.Load() && w.manualStage.Load() == nil && w.planning.Swap(false) {
			w.memoryAnswer("Cleared the planning stage. No Manual step was running.", false)
			return true
		}
		return false
	}
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		if err := w.stopManualAttempt(ctx, a.RunID, a.RequestID); err != nil {
			w.memoryAnswer("Could not stop the Manual attempt: "+err.Error(), true)
		} else {
			w.memoryAnswer("Stop requested for this Manual attempt.", false)
		}
	})
	return true
}
