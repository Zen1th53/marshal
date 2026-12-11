package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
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

func (w *Workspace) manualAttemptRunning(a marshal.ManualAttempt, now time.Time) bool {
	if !a.Finished.IsZero() {
		return false
	}
	if w.executionClient != nil && w.executionHost == nil {
		// The detached host owns the attempt. An open row alone does not
		// prove that the host is driving the run.
		session := w.marshalLive.Load()
		return session != nil && session.hostRunning.Load() && now.Before(a.Deadline)
	}
	return w.runtime.ManualAttemptRunning(a.RunID, a.RequestID)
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
	now := boardNow()
	for _, a := range w.manualAttempts(context.Background(), p.RunID) {
		if a.Stage == "review" && w.manualAttemptRunning(a, now) {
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
	mergedTasks := make(map[string]bool)
	for _, ev := range p.Board.Events {
		switch ev.Type {
		case events.EventTypeMarshalTaskDispatched:
			latestBuild[ev.TaskID] = ev.At
		case events.EventTypeMarshalTaskMerged:
			mergedTasks[ev.TaskID] = true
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
	now := boardNow()
	attempts = slices.DeleteFunc(attempts, func(a marshal.ManualAttempt) bool {
		return a.Finished.IsZero() && (p.run.State == marshal.Closed || !w.manualAttemptRunning(a, now))
	})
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
			if manualAttemptOutlived(*b, a) {
				// The record is still open, but the task has moved on: the
				// attempt's internal lines are not the owner's to read.
				continue
			}
			outcome, at = "running", a.Started
			b.ManualAttemptRunning = true
		}
		label := a.Stage
		if a.TaskID != "" {
			label = a.TaskID + " " + label
		}
		var text string
		if marshal.ManualSafeguardsOptional && a.Stage == "merge" {
			switch outcome {
			case "completed", "already in the integration history":
				if mergedTasks[a.TaskID] {
					continue // The merge event already has an Activity row.
				}
				text = a.TaskID + " merged"
				if outcome == "already in the integration history" {
					text = a.TaskID + " was already integrated"
				}
			default:
				text = joinDot(label, a.Phase, outcome)
			}
		} else if !a.Finished.IsZero() {
			// A finished attempt keeps its task, step and outcome only.
			text = joinDot(label, outcome)
		} else {
			text = fmt.Sprintf("%s · %s · %s · started %s · deadline %s",
				label, a.Phase, outcome,
				a.Started.Local().Format("Jan 2 15:04:05"), a.Deadline.Local().Format("Jan 2 15:04:05"))
		}
		b.Activity = append(b.Activity, vm.Event{
			At: at, Last: at, Kind: "manual", Count: 1, Tone: vm.ToneInfo,
			Text: text,
		})
	}
	slices.SortStableFunc(b.Activity, func(a, b vm.Event) int { return b.Last.Compare(a.Last) })
	b.Activity = b.Activity[:min(len(b.Activity), 32)]
}

// manualAttemptOutlived reports that an open build attempt's task is already
// handed in, merged or cancelled on the Board: the build ended, so the record
// that still reads "running" shows nothing to the owner.
func manualAttemptOutlived(b vm.Board, a marshal.ManualAttempt) bool {
	if a.Stage != "build" {
		return false
	}
	for _, t := range b.Tasks {
		if t.ID == a.TaskID {
			switch t.State {
			case "review", "merged", "cancelled", "dropped":
				return true
			case "waiting":
				// A hand-in the owner decides on shows as waiting with a note.
				switch t.Note {
				case "built", "accepted", doesNotCompileWord, checkFailedWord, checkNotRunWord:
					return true
				}
			}
		}
	}
	return false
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
	if all := w.runningManualAttempts(ctx); len(all) > 0 {
		return all[0], true
	}
	return marshal.ManualAttempt{}, false
}

// runningManualAttempts is every Manual attempt of the Board's run that runs
// now: the tasks of a default-edition Manual run build at the same time.
func (w *Workspace) runningManualAttempts(ctx context.Context) []marshal.ManualAttempt {
	var running []marshal.ManualAttempt
	if p := w.marshalPanel(); p != nil && p.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		now := boardNow()
		for _, a := range w.manualAttempts(ctx, p.RunID) {
			if w.manualAttemptRunning(a, now) {
				running = append(running, a)
			}
		}
	}
	return running
}

// manualAttemptsList names running attempts for a question: "T1 build, T2 build".
func manualAttemptsList(attempts []marshal.ManualAttempt) string {
	names := make([]string, 0, len(attempts))
	for _, a := range attempts {
		names = append(names, strings.TrimSpace(a.TaskID+" "+a.Stage))
	}
	return strings.Join(names, ", ")
}

// askWhichManualAttempt answers a stop that names no task while several
// Manual steps run: it stops none and says how to name one.
func (w *Workspace) askWhichManualAttempt(attempts []marshal.ManualAttempt, starting []*startingBuild) {
	list := manualAttemptsList(attempts)
	for _, b := range starting {
		list = strings.TrimPrefix(list+", "+b.task+" build (starting)", ", ")
	}
	w.memoryAnswer(fmt.Sprintf("%d Manual steps are running (%s). Nothing was stopped: type /marshal stop <task> to stop one.", len(attempts)+len(starting), list), false)
}

func (w *Workspace) stopManualAttemptKey(event KeyEvent) bool {
	if event.Type != KeyRune || event.Rune != 'X' {
		return false
	}
	running := w.runningManualAttempts(w.workers.context())
	starting := w.startingManualBuilds(running)
	if len(running) == 0 && len(starting) == 1 {
		w.stopStartingBuild(starting[0])
		return true
	}
	if len(running)+len(starting) > 1 {
		w.askWhichManualAttempt(running, starting)
		return true
	}
	if len(running) == 0 {
		if w.manualModeSeen.Load() && w.manualStage.Load() == nil && w.planning.Swap(false) {
			w.memoryAnswer("Cleared the planning stage. No Manual step was running.", false)
			return true
		}
		return false
	}
	w.requestManualAttemptStop(running[0])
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
			what := "this Manual attempt"
			if a.TaskID != "" {
				what = "the " + a.Stage + " of " + a.TaskID
			}
			w.memoryAnswer("Stop requested for "+what+".", false)
		}
	})
}

func namedManualAttempt(attempts []marshal.ManualAttempt, taskID, stage string) (marshal.ManualAttempt, bool) {
	for _, a := range attempts {
		if strings.EqualFold(a.TaskID, taskID) && (stage == "" || a.Stage == stage) {
			return a, true
		}
	}
	return marshal.ManualAttempt{}, false
}

// stopCommandStopsManualAttempt handles /marshal stop typed while a Manual
// attempt runs: the attempt's own command holds the lane, so the stop would
// wait behind the very build it is meant to end and then find nothing
// running. It stops the attempt at once instead, as Shift+X does. It
// reports false for any other command and when no Manual attempt runs.
//
// With several Manual steps running (builds of several tasks), /marshal stop
// <task> stops that task's step and a bare /marshal stop asks which.
func (w *Workspace) stopCommandStopsManualAttempt(cmd string) bool {
	f := strings.Fields(cmd)
	if len(f) < 2 || len(f) > 3 || f[0] != "/marshal" || !strings.EqualFold(f[1], "stop") {
		return false
	}
	running := w.runningManualAttempts(w.workers.context())
	starting := w.startingManualBuilds(running)
	if len(f) == 3 {
		if a, ok := namedManualAttempt(running, f[2], ""); ok {
			w.requestManualAttemptStop(a)
			return true
		}
		if b := namedStartingBuild(starting, f[2]); b != nil {
			w.stopStartingBuild(b)
			return true
		}
		w.memoryAnswer(fmt.Sprintf("No Manual step of %s is running, so nothing was stopped.", f[2]), false)
		return true
	}
	switch {
	case len(running)+len(starting) == 0:
		return false
	case len(running)+len(starting) > 1:
		w.askWhichManualAttempt(running, starting)
	case len(running) == 1:
		w.requestManualAttemptStop(running[0])
	default:
		w.stopStartingBuild(starting[0])
	}
	return true
}

// startingBuild is a Manual build this process started in the background,
// from its start until it ends; its attempt may not be recorded yet.
type startingBuild struct {
	runID, task, request string
	cancel               context.CancelCauseFunc
	stopped              atomic.Bool
}

func (w *Workspace) registerStartingBuild(runID, task, request string, cancel context.CancelCauseFunc) *startingBuild {
	b := &startingBuild{runID: runID, task: task, request: request, cancel: cancel}
	w.manualBuildsMu.Lock()
	if w.startingBuilds == nil {
		w.startingBuilds = map[*startingBuild]struct{}{}
	}
	w.startingBuilds[b] = struct{}{}
	w.manualBuildsMu.Unlock()
	return b
}

func (w *Workspace) forgetStartingBuild(b *startingBuild) {
	w.manualBuildsMu.Lock()
	delete(w.startingBuilds, b)
	w.manualBuildsMu.Unlock()
}

// startingManualBuilds are the background builds whose attempt is not
// running yet (not in running), so a stop finds them too.
func (w *Workspace) startingManualBuilds(running []marshal.ManualAttempt) []*startingBuild {
	recorded := map[string]bool{}
	for _, a := range running {
		recorded[a.RequestID] = true
	}
	var out []*startingBuild
	w.manualBuildsMu.Lock()
	for b := range w.startingBuilds {
		if !recorded[b.request] && b.cancel != nil {
			out = append(out, b)
		}
	}
	w.manualBuildsMu.Unlock()
	slices.SortFunc(out, func(a, b *startingBuild) int { return strings.Compare(a.task, b.task) })
	return out
}

// stopStartingBuild stops a build that may still be starting: its attempt
// is stopped if it was recorded meanwhile, otherwise its start is cancelled.
func (w *Workspace) stopStartingBuild(b *startingBuild) {
	b.stopped.Store(true)
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		w.cancelStartingBuild(ctx, b)
		w.memoryAnswer("Stop requested for the build of "+b.task+".", false)
	})
}

func namedStartingBuild(builds []*startingBuild, taskID string) *startingBuild {
	for _, b := range builds {
		if strings.EqualFold(b.task, taskID) {
			return b
		}
	}
	return nil
}

func (w *Workspace) cancelStartingBuild(ctx context.Context, b *startingBuild) {
	if err := w.stopManualAttempt(ctx, b.runID, b.request); err != nil {
		b.cancel(app.ManualAttemptStopCause())
	}
}
