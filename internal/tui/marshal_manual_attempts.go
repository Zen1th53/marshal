package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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
		if v := w.attached.now(); v.RunID == a.RunID && slices.Contains(v.Attempts, a.RequestID) {
			return true
		}
		// The detached host owns the attempt. An open row alone does not
		// prove that the host is driving the run.
		session := w.marshalLive.Load()
		return session != nil && session.hostRunning.Load() && (a.Deadline.IsZero() || now.Before(a.Deadline))
	}
	return w.runtime.ManualAttemptRunning(a.RunID, a.RequestID)
}

// runningAttempts are the requests of runID's attempts that this process runs.
func (w *Workspace) runningAttempts(runID string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var ids []string
	for _, a := range w.manualAttempts(ctx, runID) {
		if a.Finished.IsZero() && w.runtime.ManualAttemptRunning(runID, a.RequestID) {
			ids = append(ids, a.RequestID)
		}
	}
	return ids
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

func readManualMergeOptions(ctx context.Context, st *store.Store, p *MarshalPanel) map[string]app.ManualCheckedMerge {
	if st == nil || p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return nil
	}
	options := make(map[string]app.ManualCheckedMerge)
	for _, task := range p.run.Tasks {
		if option, err := app.ReadManualCheckedMerge(ctx, st, p.RunID, task); err == nil && option.Attempt != 0 {
			options[task.PlanTaskID] = option
		}
	}
	return options
}

// readDeliveryStop finds why the merged work of p is not delivered yet.
func (w *Workspace) readDeliveryStop(ctx context.Context, p *MarshalPanel) string {
	w.mu.RLock()
	st, rt := w.store, w.runtime
	w.mu.RUnlock()
	if st == nil || rt == nil || p.run.State != marshal.Verifying || !p.run.StandaloneManual() {
		return ""
	}
	attempts, err := st.ManualAttempts(ctx, rt.ProjectID(), p.RunID)
	if err != nil {
		return ""
	}
	return cleanBoard(w.webSecret(app.ManualDeliveryStop(p.run, attempts)))
}

// readBuildEnds finds, by task, the builds of p that ended with their Marshal
// and those that failed or reached their limit.
func (w *Workspace) readBuildEnds(ctx context.Context, p *MarshalPanel) (map[string]vm.CutOff, map[string]manualRefusal) {
	w.mu.RLock()
	st, rt := w.store, w.runtime
	w.mu.RUnlock()
	if st == nil || rt == nil || p.run.State == marshal.Closed || p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return nil, nil
	}
	attempts, err := st.ManualAttempts(ctx, rt.ProjectID(), p.RunID)
	if err != nil {
		return nil, nil
	}
	w.recallManualStop(p, attempts)
	found := make(map[string]vm.CutOff)
	for _, task := range p.run.Tasks {
		if c := vm.CutOffBuild(task, attempts, rt.ProjectRoot()); c != nil {
			c.Kept, c.Reply = cleanBoard(w.webSecret(c.Kept)), cleanBoard(w.webSecret(c.Reply))
			found[task.PlanTaskID] = *c
		}
	}
	// Reasons that cannot be read leave the task ready to build.
	reasons, _ := st.ManualBuildEnds(ctx, rt.ProjectID(), p.RunID)
	for request, reason := range reasons {
		reasons[request] = cleanBoard(w.webSecret(reason))
	}
	return found, failedBuilds(p.run, attempts, reasons)
}

// recallManualStop gives a new Marshal back what the one before it knew: that the
// owner stopped the newest build of a task that waits to be built again.
// attempts are newest first.
func (w *Workspace) recallManualStop(p *MarshalPanel, attempts []marshal.ManualAttempt) {
	if w.manualRefused.Load() != nil {
		return
	}
	i := slices.IndexFunc(attempts, func(a marshal.ManualAttempt) bool { return a.Stage == "build" })
	if i < 0 || attempts[i].Finished.IsZero() || attempts[i].Outcome != "stopped by owner" {
		return
	}
	task, ok := runTask(p.run, attempts[i].TaskID)
	if !ok || task.State != marshal.Queued || task.ResultCommit != "" {
		return
	}
	w.manualRefused.CompareAndSwap(nil, &manualRefusal{runID: p.RunID, task: task.PlanTaskID, reason: "you stopped it", started: true, at: attempts[i].Finished})
}

// runningManualReviews reports the live requests and their tasks, including
// requests waiting for a review slot. Outside Manual the task set is nil.
func (w *Workspace) runningManualReviews(p *MarshalPanel) (map[string]bool, int) {
	if p == nil || p.RunID == "" || p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return nil, 0
	}
	running := map[string]bool{}
	count := 0
	now := boardNow()
	reviewDone := func(taskID string) bool {
		if p.run.Pause != nil && p.run.Pause.Code == marshal.CodePlanCheckFix && p.run.Pause.TaskID == taskID {
			return true
		}
		task, ok := runTask(p.run, taskID)
		return p.manualReviews[taskID] != "" && ok && !task.PlanCheckRecheck
	}
	attempts, waiting := w.displayAttempts(p.RunID)
	for _, a := range attempts {
		if a.Stage == "review" && !reviewDone(a.TaskID) && w.manualAttemptRunning(a, now) {
			running[a.TaskID] = true
			count++
		}
	}
	for _, order := range waiting {
		if order.Kind == "board/review" && !reviewDone(order.TaskID) {
			running[order.TaskID] = true
			count++
		}
	}
	return running, count
}

func (w *Workspace) collectManualAttempts(b *vm.Board, p *MarshalPanel) {
	if p == nil || p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return
	}
	attempts, _ := w.displayAttempts(p.RunID)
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
				t.ReviewQueued = t.ReviewQueued || a.Stage == "review" && a.Phase == marshal.ManualReviewQueued && a.Finished.IsZero()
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
			if a.Stage == "review" {
				if line := reviewFailureLine(outcome); line != "" {
					text = joinDot(a.TaskID, line)
				}
			}
			if a.Stage == "build" && (outcome == marshal.ManualInterrupted || outcome == marshal.ManualStopped) {
				root := ""
				if w.runtime != nil {
					root = w.runtime.ProjectRoot()
				}
				text = joinDot(append([]string{text}, vm.CutOffAttempt(a, root).Lines()...)...)
			}
		} else if a.Deadline.IsZero() {
			text = joinDot(label, a.Phase)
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

func (w *Workspace) stopManualAttemptKey(event KeyEvent) bool {
	if event.Type != KeyRune || event.Rune != 'X' {
		return false
	}
	w.confirmStopKey(w.workers.context(), event, "Shift+X")
	return true
}

// manualStopKeyHint is how the Board names the key that stops the Manual
// attempt running now. It is shown only while one runs.
const manualStopKeyHint = "Ctrl+X or Shift+X twice: Stop"

func namedManualAttempt(attempts []marshal.ManualAttempt, taskID, stage string) (marshal.ManualAttempt, bool) {
	for _, a := range attempts {
		if strings.EqualFold(a.TaskID, taskID) && (stage == "" || a.Stage == stage) {
			return a, true
		}
	}
	return marshal.ManualAttempt{}, false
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

// The vitals row, Home and Web Board all ask for the same attempts.
// Cache presentation data only. Commands still read the store directly.
type manualDisplayCache struct {
	mu       sync.Mutex
	changes  boardChanges
	run      string
	attempts []marshal.ManualAttempt
	waiting  []store.DeferredOwnerOrder
}

func (w *Workspace) displayAttempts(run string) ([]marshal.ManualAttempt, []store.DeferredOwnerOrder) {
	c := &w.manualDisplay
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx := w.workers.context()
	if c.changes.changed(ctx, w.store) || c.run != run {
		var attempts []marshal.ManualAttempt
		var waiting []store.DeferredOwnerOrder
		var err error
		if w.runtime != nil && run != "" {
			attempts, err = w.store.ManualAttempts(ctx, w.runtime.ProjectID(), run)
		}
		if err == nil && w.store != nil && w.projectID != "" {
			waiting, err = w.store.WaitingBoardOrders(ctx, w.projectID, run, "")
		}
		if err != nil {
			c.changes = boardChanges{}
			if c.run != run {
				return nil, nil
			}
		} else {
			c.run, c.attempts, c.waiting = run, attempts, waiting
		}
	}
	// collectManualAttempts edits and filters the slice in place.
	return slices.Clone(c.attempts), c.waiting
}

// reviewFailureLine reads the saved attempt as well as a live review wait.
func reviewFailureLine(outcome string) string {
	name, reason := "The reviewer", ""
	if rest, ok := strings.CutPrefix(outcome, "review waits ("); ok {
		provider, detail, found := strings.Cut(rest, "): ")
		if !found {
			return ""
		}
		name, reason = app.ProviderDisplayName(provider), detail
	} else if rest, ok := strings.CutPrefix(outcome, "review stopped: "); ok {
		reason = rest
	} else {
		return ""
	}
	lower := strings.ToLower(reason)
	switch {
	case strings.Contains(lower, "invalid character"), strings.Contains(lower, "json"), strings.Contains(lower, "structured"), strings.Contains(lower, "unmarshal"):
		reason = "gave an unreadable answer"
	case strings.Contains(lower, "not supported"):
		reason = "does not support the selected model"
	case strings.Contains(lower, "sign-in"):
		reason = "needs you to sign in"
	case strings.Contains(lower, "deadline exceeded"):
		reason = "ran out of time"
	case strings.Contains(lower, "canceled"):
		reason = "was stopped"
	case strings.Contains(lower, "exit status"):
		reason = "stopped before giving an answer"
	case strings.Contains(reason, "Marshal was closed"):
		return "Not reviewed: Marshal closed during the review"
	default:
		reason = "— " + reason
	}
	return cleanBoard("Not reviewed: " + name + " " + reason)
}
