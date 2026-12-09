package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
)

var errManualAttemptFinished = errors.New("This Manual attempt is no longer running.")

func (w *Workspace) manualAttempts(ctx context.Context, runID string) []marshal.ManualAttempt {
	if w.runtime == nil || runID == "" {
		return nil
	}
	attempts, _ := w.store.ManualAttempts(ctx, w.runtime.ProjectID(), runID)
	return attempts
}

// readManualReviewOutcomes loads the durable verdicts alongside a run snapshot.
func readManualReviewOutcomes(ctx context.Context, st *store.Store, p *MarshalPanel) map[string]string {
	if st == nil || p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return nil
	}
	outcomes := make(map[string]string)
	for _, task := range p.run.Tasks {
		if task.ResultCommit == "" || task.State == marshal.Dispatched {
			continue
		}
		review, err := st.GetMarshalReview(ctx, p.RunID, task.PlanTaskID, app.MarshalReviewAttempt(task))
		if err == nil {
			if outcome := app.ManualReviewOutcome(review.Value.Verdict, task.State); outcome != "" {
				outcomes[task.PlanTaskID] = outcome
			}
		}
	}
	return outcomes
}

// runningManualReviews is the tasks of a Manual run whose review attempt is
// open now, as a non-nil set (empty when none), and nil outside Manual.
func (w *Workspace) runningManualReviews(p *MarshalPanel) map[string]bool {
	if p == nil || p.RunID == "" || p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return nil
	}
	running := map[string]bool{}
	for _, a := range w.manualAttempts(context.Background(), p.RunID) {
		if a.Stage == "review" && a.Finished.IsZero() {
			running[a.TaskID] = true
		}
	}
	return running
}

func (w *Workspace) collectManualAttempts(b *vm.Board, p *MarshalPanel) {
	if p == nil || p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return
	}
	attempts := w.manualAttempts(w.workers.context(), p.RunID)
	// Older attempt records only say "completed". Match the current
	// review to the latest such attempt since the current build started.
	latestBuild := make(map[string]time.Time)
	for _, ev := range p.Board.Events {
		if ev.Type == events.EventTypeMarshalTaskDispatched {
			latestBuild[ev.TaskID] = ev.At
		}
	}
	seenReview := make(map[string]bool)
	for i := range attempts {
		a := &attempts[i]
		if a.Stage == "review" && !a.Finished.IsZero() && !seenReview[a.TaskID] {
			seenReview[a.TaskID] = true
			if a.Outcome == "completed" && !a.Started.Before(latestBuild[a.TaskID]) {
				a.Outcome = firstSet(p.manualReviews[a.TaskID], a.Outcome)
			}
		}
		a.Phase = w.webSecret(a.Phase)
		a.Outcome = w.webSecret(a.Outcome)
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
	w.requestManualAttemptStop(a)
	return true
}

// manualStopKeyHint is how the Board names the key that stops the Manual
// attempt running now. It is shown only while one runs.
const manualStopKeyHint = "Shift+X stops it"

// requestManualAttemptStop asks the running Manual attempt a to stop, off
// the command lane, and answers on the Board. Shift+X and a typed
// /marshal stop both end here.
func (w *Workspace) requestManualAttemptStop(a marshal.ManualAttempt) {
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		if err := w.stopManualAttempt(ctx, a.RunID, a.RequestID); err != nil {
			w.memoryAnswer("Could not stop the Manual attempt: "+err.Error(), true)
		} else {
			w.memoryAnswer("Stop requested for this Manual attempt.", false)
		}
	})
}

// stopCommandStopsManualAttempt handles /marshal stop typed while a Manual
// attempt runs: the attempt's own command holds the lane, so the stop would
// wait behind the very build it is meant to end and then find nothing
// running. It stops the attempt at once instead, as Shift+X does. It
// reports false for any other command and when no Manual attempt runs.
func (w *Workspace) stopCommandStopsManualAttempt(cmd string) bool {
	if f := strings.Fields(cmd); len(f) != 2 || f[0] != "/marshal" || !strings.EqualFold(f[1], "stop") {
		return false
	}
	a, ok := w.runningManualAttempt(w.workers.context())
	if !ok {
		return false
	}
	w.requestManualAttemptStop(a)
	return true
}
