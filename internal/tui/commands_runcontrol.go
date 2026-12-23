package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/google/uuid"
)

// runExecuting reports whether an executor still owns a run: a lane paused
// mid-turn whose turn is still finishing. Tests replace it.
var runExecuting = func(service *app.ExecutionService, runID string) bool {
	return service.Engine().IsExecuting(runID)
}

// runsExecuting is runExecuting for the session's execution service; it
// reports false for every run when there is none.
func runsExecuting(a *runtimeControlAuthority) func(string) bool {
	if a == nil {
		return func(string) bool { return false }
	}
	service, err := a.execution()
	if err != nil {
		return func(string) bool { return false }
	}
	return func(runID string) bool { return runExecuting(service, runID) }
}

// noteRunControl counts this session's runs that pause and resume can take
// now, for the palette's "pause the run" and "resume the run" rows. It reads
// the runs, so it runs where the store is read already (RefreshState, the
// Board's follow), never on the paint path.
func (w *Workspace) noteRunControl(ctx context.Context) {
	if w.cmd == nil {
		return
	}
	a, runs, err := w.cmd.sessionRuns(ctx)
	if err != nil {
		return
	}
	m := w.marshalSession()
	m.mu.Lock()
	open := m.runID != ""
	m.mu.Unlock()
	pause, resume := runControlCounts(runs, waitingForMarshal(open, m.dispatchHeld(), runsExecuting(a)))
	w.runPausable.Store(pause)
	w.runResumable.Store(resume)
}

// runControlCounts is how many of runs /pause and /resume can each take; a
// run waiting reports is already resumed and only waits for the Marshal to
// continue it.
func runControlCounts(runs []execution.ExecutionRun, waiting func(execution.ExecutionRun) bool) (pause, resume int32) {
	for _, run := range runs {
		if run.State == execution.RunRunning {
			pause++
		}
		if run.State == execution.RunPaused && !waiting(run) {
			resume++
		}
	}
	return pause, resume
}

// waitingForMarshal reports, for a paused run, whether it is already resumed
// as far as the person is concerned: a Marshal run is open, its dispatch is
// no longer held, and the run is a lane the Marshal continues itself
// (marshalContinues) on its next dispatch.
func waitingForMarshal(marshalOpen, held bool, executing func(string) bool) func(execution.ExecutionRun) bool {
	return func(run execution.ExecutionRun) bool {
		return marshalOpen && !held && marshalContinues(run, executing)
	}
}

const runControlTries = 5

// controlExecutionRuns applies Stop or Continue to the selected session
// runs. Each mutation uses the current version through the operator boundary.
func (h *CommandHandler) controlExecutionRuns(ctx context.Context, a *runtimeControlAuthority, targets []execution.ExecutionRun, operation string, state execution.RunState) error {
	if len(targets) == 0 {
		return nil
	}
	if a == nil || a.localControl == nil {
		return errors.New("local operator authority is unavailable")
	}
	service, err := a.execution()
	if err != nil {
		return err
	}
	// A Stop on a parent fences its running task lanes as well.
	slices.SortStableFunc(targets, func(x, y execution.ExecutionRun) int {
		return min(1, len(y.TaskLanes)) - min(1, len(x.TaskLanes))
	})
	owner := a.localControl.Context(ctx)
	var failures error
	control := func(target execution.ExecutionRun) error {
		current, err := service.Engine().GetRun(ctx, target.RunID)
		if err != nil {
			return err
		}
		if current.State != state || operation == "resume" && !current.StoppedByOperator {
			return nil
		}
		envelope := app.CommandEnvelope{
			ProjectID: a.runtime.ProjectIdentity(), SessionID: a.sessionID, TargetID: "run:" + current.RunID,
			ExpectedVersion: current.Version, IdempotencyKey: uuid.NewString(),
		}
		if a.mutationClient != nil {
			_, err = a.submitRunControl(owner, envelope, operation)
		} else {
			_, err = runControlEach(owner, a.runtime, envelope, operation)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", runControlName(target), err)
		}
		return nil
	}
	for _, target := range targets {
		err := control(target)
		// A part that saved in between has another version: it is read and
		// asked again, so that a Stop does not leave it running.
		for try := 1; try < runControlTries && (errors.Is(err, execution.ErrRunConflict) || errors.Is(err, model.ErrConflict)) && ctx.Err() == nil; try++ {
			err = control(target)
		}
		failures = errors.Join(failures, err)
	}
	h.ws.noteRunControl(ctx)
	return failures
}

// runControlEach is the per-run writer used by Stop and Continue.
// Tests replace it to fail one run or to keep resume from restarting
// execution.
var runControlEach = func(ctx context.Context, r *app.Runtime, e app.CommandEnvelope, operation string) (execution.RunControlResult, error) {
	return r.CommandRunControl(ctx, e, operation)
}

// runControlName names a run as the person knows it: its task for a task
// lane, "one part of the run" otherwise. It never shows a run id.
func runControlName(run execution.ExecutionRun) string {
	if run.LaneTaskID != "" {
		return "task " + run.LaneTaskID
	}
	return "one part of the run"
}

// marshalContinues reports whether the Marshal continues a paused run itself
// on resume: a task lane whose task has not finished and that no executor
// owns (it was paused before its turn). Its dispatch reopens the same lane
// and runs it under the Marshal's own collection; resuming it here would
// restart it outside that. A lane paused mid-turn is still owned by its
// executor, which finishes the turn: it is resumed like any run, so that
// executor ends the lane as it ends one never paused.
func marshalContinues(run execution.ExecutionRun, executing func(string) bool) bool {
	if run.ParentRunID == "" || run.LaneTaskID == "" || executing(run.RunID) {
		return false
	}
	state := run.Tasks[run.LaneTaskID].State
	return state != execution.TaskCompletedPendingVerify && !state.IsTerminal()
}

type runCancelPreview struct {
	id       string
	version  int64
	sequence uint64
}

func (h *CommandHandler) confirmRunCancel(ctx context.Context, args []string, sequence uint64) (string, error) {
	if isAutomaticProposalContext(ctx) {
		return "", errors.New("Cancelling a run requires the owner")
	}
	const usage = "Type /cancel run:<id> to preview cancellation."
	preview := h.asked(ctx).cancelPreview.Swap(nil)
	if len(args) < 1 || len(args) > 2 || !strings.HasPrefix(args[0], "run:") {
		return usage, nil
	}
	confirm := len(args) == 2
	if confirm && (!strings.EqualFold(args[1], "confirm") || preview == nil || preview.id != args[0] || preview.sequence+1 != sequence) {
		return usage, nil
	}
	a, runs, err := h.sessionRuns(ctx)
	if err != nil {
		return "", err
	}
	if a == nil || a.localControl == nil {
		return msgNothingChanged, nil
	}
	for _, run := range runs {
		if "run:"+run.RunID != args[0] || run.State.IsTerminal() {
			continue
		}
		if !confirm {
			h.asked(ctx).cancelPreview.Store(&runCancelPreview{id: args[0], version: run.Version, sequence: sequence})
			return "Cancel " + args[0] + " and end its work? To confirm, type /cancel " + args[0] + " confirm.", nil
		}
		if run.Version != preview.version {
			return "The run changed. " + usage, nil
		}
		_, err := a.submitRunControl(a.localControl.Context(ctx), app.CommandEnvelope{
			ProjectID: a.runtime.ProjectIdentity(), SessionID: a.sessionID, TargetID: args[0],
			ExpectedVersion: preview.version, IdempotencyKey: uuid.NewString(),
		}, "cancel")
		if err != nil {
			return "", err
		}
		return "Cancelled " + args[0] + ".", nil
	}
	return "No cancellable run of this session matches " + args[0] + ".", nil
}

// The terminal and the authenticated Web Board take the same serialized path.
func (h *CommandHandler) controlWork(ctx context.Context, resume bool, revision *int64) (string, error) {
	if isAutomaticProposalContext(ctx) {
		return "", errors.New("Stop and Continue require the owner")
	}
	h.workControlMu.Lock()
	defer h.workControlMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if revision != nil && h.workControlRev.Load() != *revision {
		return "", errors.New("Stop or Continue was already used; refresh and try again")
	}
	defer func() {
		h.workControlRev.Add(1)
		h.ws.requestRepaint()
	}()
	if resume {
		return h.continueWork(ctx)
	}
	return h.stopWork(ctx)
}

func (h *CommandHandler) stopWork(ctx context.Context) (string, error) {
	w := h.ws
	h.stops.Add(1) // before anything is listed: see app.WithStopCheck
	w.disarmQuotaResume()
	m := w.marshalSession()
	m.mu.Lock()
	runID, service := m.runID, m.service
	m.mu.Unlock()
	// Stop is the owner's explicit action: automatic retries start counting
	// again from the first attempt, as Continue does.
	w.resetAutomaticRefusalSuppression(runID, "")

	paused := w.runPausedNow(ctx, m, runID)
	stopped := false // something was running and this call stopped it
	step := w.marshalStepRunning()
	a, runs, readErr := h.sessionRuns(ctx)
	var failures error
	// Fence new work before interrupting workers. Record only the runs that
	// were eligible before the pause, including lanes paused by their parent.
	if readErr == nil && a != nil && a.localControl != nil {
		if runID != "" && !m.dispatchHeld() && w.marshalStepRunning() {
			m.holdDispatch(runID)
			h.stoppedDispatch = runID
		}
		var targets []execution.ExecutionRun
		for _, run := range runs {
			if run.State == execution.RunRunning {
				targets = append(targets, run)
			}
		}
		stopped = len(targets) != 0
		failures = errors.Join(failures, h.controlExecutionRuns(ctx, a, targets, "interrupt", execution.RunRunning))
	} else {
		failures = errors.Join(failures, readErr)
	}

	var reviews []string // of these tasks, ended here
	hostRunning := false
	if w.executionClient != nil && runID != "" {
		snapshot, err := w.executionClient.Snapshot(ctx, control.MarshalExecution{ID: runID})
		if err == nil {
			hostRunning = snapshot.MarshalExecution.Running
		} else if !errors.Is(err, model.ErrNotFound) {
			failures = errors.Join(failures, err)
		}
	}
	if service == nil && w.runtime != nil {
		service = w.runtime.Marshal()
	}
	if runID != "" && service != nil && (hostRunning || service.ActiveExecution(runID) != "") {
		run, err := service.Snapshot(ctx, runID)
		if err == nil && run.State != marshal.AwaitingUser && run.State != marshal.Closed && run.CommandFence != "stop" {
			if _, err = w.marshalRunCommand(ctx, service, runID, app.RunCommandInput{Operation: "stop"}); err == nil {
				h.stoppedMarshal, stopped = runID, true
			}
		}
		if err != nil {
			failures = errors.Join(failures, err)
		} else if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
			// The run is held now, so no other review starts in it.
			reviews = service.StopReviews(runID)
			stopped = stopped || len(reviews) != 0
		}
	} else if p := w.marshalPanel(); p != nil && p.RunID == runID && w.marshalStepRunning() && runCarriedOut(p.State) &&
		p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		h.stoppedMarshal, stopped = runID, true
		w.marshalStop()
	}
	// An out-of-limit pause the host recovers by itself has no card, so Stop is
	// the owner's lever on it: the run's stop fence takes it back (the host
	// recovers nothing under a fence) and the paused card returns for the
	// owner's answer.
	if runID != "" && service != nil && w.executionHost != nil {
		if run, err := service.Snapshot(ctx, runID); err == nil && w.executionHost.RecoversLimitPause(runID, run) {
			stopped = true
			if _, err := w.marshalRunCommand(ctx, service, runID, app.RunCommandInput{Operation: "stop"}); err != nil {
				failures = errors.Join(failures, err)
			}
		}
	}

	if mark := w.manualStage.Load(); mark != nil && w.manualStage.CompareAndSwap(mark, nil) {
		mark.cancel()
		h.stoppedPlanning, stopped = mark, true
	}
	attempts := w.runningManualAttempts(ctx)
	for _, attempt := range attempts {
		err := w.stopManualAttempt(ctx, attempt.RunID, attempt.RequestID)
		if err == nil {
			h.stoppedManual, stopped = append(h.stoppedManual, attempt), true
		} else if !errors.Is(err, errManualAttemptFinished) {
			failures = errors.Join(failures, fmt.Errorf("stop %s: %w", attempt.Stage, err))
		}
	}
	for _, build := range w.startingManualBuilds(attempts) {
		if build.stopped.CompareAndSwap(false, true) {
			w.cancelStartingBuild(ctx, build)
			stopped = true
			h.stoppedManual = append(h.stoppedManual, marshal.ManualAttempt{
				RunID: build.runID, TaskID: build.task, RequestID: build.request, Stage: "build",
			})
		}
	}
	// The owner's check of a built task belongs to no step that ended above.
	var checks []string
	if w.stopsWorkers() {
		checks = w.runtime.StopChecks()
		stopped = stopped || len(checks) != 0
	}
	// Listed before anything below ends one, so the answer counts them.
	workers := w.liveWorkers()
	if w.executionClient == nil {
		stopped = w.marshalStopFor(marshalStopByOwner) != marshalNothingToStop || stopped
	}
	stopped = w.cancelGovernedDispatches() || stopped
	failures = errors.Join(failures, w.stopWorkers(ctx, workers))
	waits, err := w.takeBackLimitWaits(ctx, service, runID)
	stopped = stopped || len(waits) != 0
	if failures = errors.Join(failures, err); failures != nil {
		return "", failures
	}
	if paused && !stopped && len(workers) == 0 {
		return alreadyPausedAnswer, nil
	}
	if paused && !stopped && !w.stopsWorkers() {
		return "The run is already paused, but a worker still runs in the Marshal that hosts this project. Stop it there.", nil
	}
	if !stopped && !step && !hostRunning && len(workers) == 0 && w.stopsWorkers() {
		return nothingRunsAnswer, nil
	}
	answer := "Stop requested. Worktrees, branches and hand-ins are kept."
	if len(checks) != 0 {
		answer += " Your check of " + strings.Join(checks, ", ") + " is stopped; it gave no result."
	}
	if len(reviews) != 0 {
		answer += " The review of " + strings.Join(reviews, ", ") + " is stopped; it gave no result, and Continue has the work reviewed again."
	}
	if len(waits) != 0 {
		answer += " Nothing starts by itself after the reset any more: the card of the " + strings.Join(waits, ", the ") + " asks you again."
	}
	return answer, nil
}

// liveWorker is one task worker whose process is proven to run now.
type liveWorker struct {
	app.NativeAgentRecord
	owned bool // this process runs it
}

// liveWorkers lists the task workers of this project that run now: the ones
// this process runs, then every recorded one whose exact process is still
// there. A process ID used again by another program never matches.
func (w *Workspace) liveWorkers() []liveWorker {
	var out []liveWorker
	for _, task := range w.workerTransport().Tasks() {
		out = append(out, liveWorker{task.Record, true})
	}
	root := w.providerRoot()
	if root == "" {
		return out
	}
	// A record that cannot be read names no process that could be proven.
	records, _ := app.WorkerAttempts(root)
	for _, record := range records {
		if record.Supervisor.PID <= 0 || record.Supervisor.Start == "" ||
			slices.ContainsFunc(out, func(l liveWorker) bool { return l.Supervisor == record.Supervisor }) {
			continue
		}
		if running, err := processgroup.RunningReference(record.Supervisor); err == nil && running {
			out = append(out, liveWorker{record, false})
		}
	}
	return out
}

// stopsWorkers reports whether this process may end the project's workers. A
// terminal attached to another Marshal leaves them to that one.
func (w *Workspace) stopsWorkers() bool {
	return w.executionHost != nil || w.executionClient == nil && (w.runtime == nil || w.runtime.IsLifecycleOwner())
}

// stopWorkers ends the workers: one of this process through the transport that
// runs it, which knows then that the owner stopped it, any other by its
// recorded process, checked again right before the signal.
func (w *Workspace) stopWorkers(ctx context.Context, workers []liveWorker) error {
	if !w.stopsWorkers() {
		return nil
	}
	var failures error
	for _, worker := range workers {
		if worker.owned {
			if found, err := w.workerTransport().StopTask(ctx, worker.ID); found || err != nil {
				failures = errors.Join(failures, err)
				continue
			}
		}
		if worker.Supervisor.PID <= 0 || worker.Supervisor.Start == "" {
			continue
		}
		if running, err := processgroup.RunningReference(worker.Supervisor); err == nil && !running {
			continue
		}
		if err := driver.StopRecovered(worker.Supervisor); err != nil {
			failures = errors.Join(failures, fmt.Errorf("stop worker of %s: %w", worker.TaskID, err))
		}
	}
	return failures
}

// alreadyPausedAnswer is Stop and Pause on a run that is paused with nothing
// left to stop: it must not read as if this command had stopped something.
const alreadyPausedAnswer = "The run is already paused. Nothing was running; worktrees, branches and hand-ins are kept."

// nothingRunsAnswer is Stop and Pause when there was nothing to stop.
const nothingRunsAnswer = "Nothing is running. Worktrees, branches and hand-ins are kept."

// runPausedNow reports whether the run waits paused with no step of it
// running, as Stop finds it before it does anything.
func (w *Workspace) runPausedNow(ctx context.Context, m *marshalSession, runID string) bool {
	if runID == "" || w.marshalStepRunning() {
		return false
	}
	if m.pausedFor(runID) {
		return true
	}
	if w.runtime == nil {
		return false
	}
	run, err := w.runtime.Marshal().Snapshot(ctx, runID)
	return err == nil && run.State == marshal.AwaitingUser && run.Pause != nil
}

// Only the safety decision card can supply consent bound to a limit notice.
type safetyContinueKey struct{}

// A paused card's recovery acts on the run the owner confirmed.
type pausedRunKey struct{}

var errPausedRunChanged = errors.New("the paused run changed; look at the current card and try again")

// A paused final-check card can only continue the run it showed.
type finalCheckContinueKey struct{}

type finalCheckTarget struct {
	runID, pauseBinding string
}

func checkFinalCheckPause(run marshal.Run) error {
	if run.Pause.ResumeState != marshal.Verifying {
		reason := cleanBoard(app.RedactApprovalText(strings.Join(run.Pause.Resolutions, " ")))
		return errors.New(firstSet(reason, "the run has no final check available to restart"))
	}
	for _, task := range run.Tasks {
		if task.State == marshal.Escalated {
			return errors.New("resolve the escalated task " + task.PlanTaskID + " before rerunning the final check")
		}
	}
	return nil
}

const chooseSafetyAnswer = "Choose an answer on the safety decision card."

type boardContinueKey struct{}

type boardContinueTarget struct {
	decision, pause string
}

// continueBoardPause dispatches the same bound action as the From-you card.
func (h *CommandHandler) continueBoardPause(ctx context.Context) (string, error, bool) {
	w := h.ws
	bound, hasBinding := ctx.Value(boardContinueKey{}).(boardContinueTarget)
	if !hasBinding {
		return "", nil, false
	}
	now := time.Now()
	changed := func() (string, error, bool) {
		w.refreshOwnerCardSoon()
		if z, ok := w.v2PauseNow(now); ok && z.card.Title != "" {
			return "", fmt.Errorf("the Board changed; answer this card first: %s", z.card.Title), true
		}
		return "", errors.New("the Board changed; review the current From you action"), true
	}
	if d, ok := w.v2HomeDecisionNow(now); ok && (d.card.Resume || d.kind == decisionRequirements) {
		if bound.decision != w.decisionRevision(d) {
			return changed()
		}
		switch d.kind {
		case decisionPlan:
			text, err := w.decidePlanFromYou(ctx, d, true)
			if errors.Is(err, errPlanCardChanged) || errors.Is(err, model.ErrConflict) {
				return changed()
			}
			return text, err, true
		case decisionRequirements:
			err := w.confirmRequirementsCard(d)
			return "Requirements sent to the Marshal.", err, true
		}
	}
	z, ok := w.v2PauseNow(now)
	if ok && z.cause == pauseSafety && bound == (boardContinueTarget{}) {
		return "", errors.New(chooseSafetyAnswer), true // Continue without a card
	}
	if bound.decision != "" || ok && bound.pause != z.enter.binding || !ok && bound.pause != "" {
		return changed()
	}
	if !ok {
		return "", nil, false
	}
	if z.wait {
		w.armQuotaResume(context.Background(), z.until)
		return "Waiting for provider capacity to resume.", nil, true
	}
	if z.card.Kind == pauseRework && !z.card.AmendedPlanReady {
		text, err := w.continueRework(ctx, z)
		return text, err, true
	}
	if z.enter.action == marshal.PauseUsePlan && !z.card.AmendedPlanReady {
		w.postUI(ctx, w.openSay)
		return z.card.Will, nil, true
	}
	ctx = context.WithValue(pauseContinueContext(ctx, z), pausedRunKey{}, z.runID)
	if z.enter.amendment.PlanID != "" {
		ctx = context.WithValue(ctx, amendedPlanKey{}, z.enter.amendment)
	}
	var text string
	for _, command := range z.enter.commands {
		var err error
		if command == "continue" {
			// Already inside the serialized work-control path.
			text, err = h.continueWork(ctx)
		} else {
			text, err = boardStopHandle(w, ctx, command)
		}
		if err != nil {
			return text, err, true
		}
	}
	return text, nil, true
}

func (h *CommandHandler) continueWork(ctx context.Context) (string, error) {
	w := h.ws
	if ctx.Value(pausedRunKey{}) == nil {
		if text, err, handled := h.continueBoardPause(ctx); handled {
			return text, err
		}
	}
	m := w.marshalSession()
	m.mu.Lock()
	runID, service := m.runID, m.service
	m.mu.Unlock()
	var run marshal.Run
	if service == nil && w.runtime != nil {
		service = w.runtime.Marshal()
	}
	if service != nil {
		var err error
		if runID == "" {
			runID, run, err = w.latestAdmittedMarshalRun(ctx)
		} else {
			run, err = service.Snapshot(ctx, runID)
		}
		if err != nil && !errors.Is(err, model.ErrNotFound) {
			return "", err
		}
	}
	cardRun, _ := ctx.Value(pausedRunKey{}).(string)
	if cardRun != "" && (cardRun != runID || run.State == "") {
		return "", errPausedRunChanged
	}
	if run.Pause.SafetyDecision() {
		binding, _ := ctx.Value(safetyContinueKey{}).(string)
		if binding == "" || binding != run.Pause.NoticeID {
			return chooseSafetyAnswer, nil
		}
	}
	if run.Pause != nil && (run.Pause.Action == marshal.PauseUsePlan || run.State == marshal.Drafting && run.AmendmentPendingResume) {
		w.refreshOwnerCardSoon()
		return "", errors.New("the run now waits for its amended plan; review the current From you action")
	}
	target, bound := ctx.Value(finalCheckContinueKey{}).(finalCheckTarget)
	finalCheck := run.State == marshal.AwaitingUser && pauseCause(run.Pause) == pauseFinalCheck
	if bound && (!finalCheck || target.runID != runID || target.pauseBinding != finalCheckPauseBinding(runID, run.Pause)) {
		return "", errors.New("the final-check pause changed; look at the current run and try again")
	}
	if finalCheck {
		if err := checkFinalCheckPause(run); err != nil {
			return "", err
		}
		if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
			return "", errors.New("use Final check or /marshal check for this Manual run")
		}
		return w.marshalResume(context.WithValue(ctx, finalCheckContinueKey{}, finalCheckTarget{runID, finalCheckPauseBinding(runID, run.Pause)}))
	}
	// Said before anything of the stop is taken back.
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual || cardRun != "" {
		if err := service.OwnerConversationIn(runID, run); err != nil {
			return "", err
		}
	} else if err := h.stoppedBuildsTakenOver(service); err != nil {
		return "", err
	}
	pausedByStop := run.Pause != nil && (run.Pause.Code == marshal.CodeExecutionPaused ||
		run.Pause.Code == marshal.CodeOperatorIntervention && run.Pause.Reason == "operator requested stop")
	if cardRun != "" && !pausedByStop && !m.pausedFor(cardRun) {
		// A card can resume an idle run after retrying or moving a task,
		// even after that action clears the pause.
		if run.State == marshal.Closed || run.State == marshal.Drafting {
			return "", errPausedRunChanged
		}
		if err := h.resumeStoppedParts(ctx, cardRun); err != nil {
			return "", err
		}
		reply, err := w.marshalResume(ctx)
		if err == nil {
			h.forgetStop(cardRun)
		}
		return reply, err
	}
	// The writer's Stop fence also lets an owner recover a stopped run
	// after reopening the Board.
	if h.stoppedMarshal == "" && run.CommandFence == "stop" && run.Pause != nil &&
		run.Pause.Code == marshal.CodeOperatorIntervention && run.Pause.Reason == "operator requested stop" {
		h.stoppedMarshal = runID
	}
	if h.stoppedMarshal != "" && h.stoppedMarshal != runID {
		return "", errors.New("open the run that Stop interrupted before continuing it")
	}
	if h.stoppedMarshal != "" && (w.marshalStepRunning() || service != nil && service.ActiveExecution(runID) != "") {
		return "", errors.New("the run is still stopping; Continue is available after it settles")
	}
	if h.stoppedMarshal != "" && run.State == marshal.AwaitingUser && !pausedByStop {
		return "", errors.New("the run now waits for a separate decision on the Board")
	}

	a, before, err := h.sessionRuns(ctx)
	if err != nil {
		return "", err
	}
	var stoppedRuns []execution.ExecutionRun
	for _, part := range before {
		if !part.StoppedByOperator || part.State != execution.RunPaused {
			continue
		}
		if runsExecuting(a)(part.RunID) {
			return "", errors.New("workers are still stopping; Continue is available after they settle")
		}
		stoppedRuns = append(stoppedRuns, part)
		if pausedByStop && run.Pause.Code == marshal.CodeExecutionPaused && run.Process05Bound &&
			part.PlanID == run.PlanID && part.PlanVersion == run.PlanVersion {
			h.stoppedMarshal = runID
		}
	}
	mark := h.stoppedPlanning
	if mark != nil {
		select {
		case <-mark.done:
		default:
			return "", errors.New("planning is still stopping; Continue is available after it settles")
		}
	}
	changed := len(stoppedRuns) > 0 || h.stoppedMarshal != "" || len(h.stoppedManual) > 0 || h.stoppedDispatch != "" || mark != nil
	if err := h.controlExecutionRuns(ctx, a, stoppedRuns, "resume", execution.RunPaused); err != nil {
		return "", err
	}
	if h.stoppedDispatch != "" {
		if m.pausedFor(h.stoppedDispatch) {
			m.releaseDispatch()
		}
		h.stoppedDispatch = ""
	}
	var resumedMarshal string
	if h.stoppedMarshal != "" {
		reply, err := w.marshalResume(ctx)
		if err != nil {
			return "", err
		}
		h.stoppedMarshal = ""
		resumedMarshal = reply
	}
	if mark != nil && mark.resume != nil {
		if w.manualStage.Load() != nil {
			return "", errors.New("a new planning step is already running")
		}
		if !w.workers.start(context.WithoutCancel(ctx), &w.commandWG, func(bg context.Context) {
			reply, err := mark.resume(bg)
			w.recordCommandResult("continue", reply, err)
		}) {
			return "", errors.New("the workspace is closing")
		}
		resumedMarshal = strings.TrimSpace(resumedMarshal + " Continuing the stopped planning step.")
	}
	h.stoppedPlanning = nil
	if len(h.stoppedManual) > 0 {
		reply, err := h.continueManualWork(ctx)
		return strings.TrimSpace(resumedMarshal + " " + reply), err
	}
	if resumedMarshal != "" {
		return resumedMarshal, nil
	}
	// A retry or a move after Stop answers the pause, so nothing above
	// names the run as stopped although its execution was: with its parts
	// resumed, the run itself goes on too.
	if slices.ContainsFunc(stoppedRuns, func(part execution.ExecutionRun) bool { return executesRun(part, run) }) &&
		run.State != marshal.AwaitingUser && run.State != marshal.Closed && run.State != marshal.Drafting &&
		service != nil && service.ActiveExecution(runID) == "" {
		return w.marshalResume(ctx)
	}
	if changed {
		return "Continuing work stopped here.", nil
	}
	// The same command also enters the runtime's normal recovery path
	// when no work was stopped here and the open run needs recovery.
	if runID != "" && run.State != marshal.Closed && run.State != marshal.Drafting {
		p := w.marshalPanel()
		if run.State == marshal.AwaitingUser || run.Operation != nil || run.CommandFence != "" || p != nil && p.RunID == runID && p.Stopped {
			return w.marshalResume(ctx)
		}
		// Finished work that the owner closes has nothing left to resume. It
		// is asked before the crash below: such a run has no driver either.
		if run.State == marshal.Verifying && !w.marshalStepRunning() && !app.OwnerDeliveryRequired(run) {
			return "Nothing to continue: the work is finished and merged into the run. Type /marshal close to move it to your branch.", nil
		}
		// Marshal ended while the run was carried out, and nothing took it
		// on since. A run that waited for its Deliver card is one of these:
		// only the resumed run can ask for the delivery again.
		if (recoveredRunContinues(run) || w.firstStartCutOff(ctx, run)) && !w.marshalDriving(runID) && !w.marshalStepRunning() && (service == nil || service.ActiveExecution(runID) == "") {
			return w.marshalResume(ctx)
		}
	}
	return "There is no work stopped here to continue.", nil
}

// executesRun reports whether part is an execution of the Marshal run's plan.
func executesRun(part execution.ExecutionRun, run marshal.Run) bool {
	return run.Process05Bound && part.PlanID == run.PlanID && part.PlanVersion == run.PlanVersion
}

// firstStartCutOff reports whether Marshal ended while an Auto run started its
// first task. The run is then still recorded as approved, but its execution
// exists. A plan that was only approved has none.
func (w *Workspace) firstStartCutOff(ctx context.Context, run marshal.Run) bool {
	if run.State != marshal.Approved || run.Pause != nil || run.Settings.EffectiveWorkMode() == marshal.WorkModeManual ||
		w.runtime == nil || w.runtime.Execution() == nil {
		return false
	}
	parts, err := w.runtime.Execution().ListRuns(ctx)
	return err == nil && slices.ContainsFunc(parts, func(part execution.ExecutionRun) bool { return executesRun(part, run) })
}

// resumeStoppedParts takes back the owner's Stop for runID before a retry, a
// move or a card resumes it: the execution parts Stop paused become ready and
// its hold on new work ends. Otherwise the resumed run finds its own
// execution stopped and cannot start the task. It changes nothing for a run
// that was not stopped.
func (h *CommandHandler) resumeStoppedParts(ctx context.Context, runID string) error {
	w := h.ws
	if isAutomaticProposalContext(ctx) || w.runtime == nil {
		return nil
	}
	run, err := w.runtime.Marshal().Snapshot(ctx, runID)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	a, parts, err := h.sessionRuns(ctx)
	if err != nil {
		return err
	}
	var stopped []execution.ExecutionRun
	for _, part := range parts {
		if !part.StoppedByOperator || part.State != execution.RunPaused || !executesRun(part, run) {
			continue
		}
		if runsExecuting(a)(part.RunID) {
			return errors.New("workers are still stopping; Continue is available after they settle")
		}
		stopped = append(stopped, part)
	}
	if err := h.controlExecutionRuns(ctx, a, stopped, "resume", execution.RunPaused); err != nil {
		return err
	}
	if m := w.marshalSession(); m.pausedFor(runID) {
		m.releaseDispatch()
	}
	return nil
}

// forgetStop drops what Stop remembered of runID once the run goes on by
// another way than Continue. The caller holds workControlMu.
func (h *CommandHandler) forgetStop(runID string) {
	if h.stoppedMarshal == runID {
		h.stoppedMarshal = ""
	}
	if h.stoppedDispatch == runID {
		h.stoppedDispatch = ""
	}
}

// resumeAfterDecision resumes the run once the owner retried or moved a task.
func (w *Workspace) resumeAfterDecision(ctx context.Context) error {
	m := w.marshalSession()
	m.mu.Lock()
	runID := m.runID
	m.mu.Unlock()
	if runID == "" || w.cmd == nil {
		_, err := w.marshalResume(ctx)
		return err
	}
	w.cmd.workControlMu.Lock()
	defer w.cmd.workControlMu.Unlock()
	if err := w.cmd.resumeStoppedParts(ctx, runID); err != nil {
		return err
	}
	if _, err := w.marshalResume(ctx); err != nil {
		return err
	}
	w.cmd.forgetStop(runID)
	return nil
}

// stoppedBuildsTakenOver refuses when the owner has a conversation open on every
// Manual build that Continue would start.
func (h *CommandHandler) stoppedBuildsTakenOver(service *app.MarshalService) (refused error) {
	for _, stopped := range h.stoppedManual {
		if stopped.Stage != "build" {
			return nil
		}
		err := service.OwnerConversationOn(stopped.RunID, marshal.Task{PlanTaskID: stopped.TaskID})
		if err == nil {
			return nil
		}
		refused = err
	}
	return refused
}

// Continue re-admits reversible Manual work from the attempt that Stop
// interrupted. Merge and delivery have their own owner commands.
func (h *CommandHandler) continueManualWork(ctx context.Context) (string, error) {
	w := h.ws
	var failures error
	remaining := h.stoppedManual[:0]
	started := 0
	for _, stopped := range h.stoppedManual {
		if stopped.Stage != "build" && stopped.Stage != "review" && stopped.Stage != "check" {
			failures = errors.Join(failures, fmt.Errorf("the stopped Manual %s needs its own owner command", stopped.Stage))
			continue
		}
		if stopped.Stage == "build" {
			if err := w.runtime.Marshal().OwnerConversationOn(stopped.RunID, marshal.Task{PlanTaskID: stopped.TaskID}); err != nil {
				remaining = append(remaining, stopped)
				failures = errors.Join(failures, err)
				continue
			}
		}
		attempts, err := w.store.ManualAttempts(ctx, w.runtime.ProjectID(), stopped.RunID)
		if err != nil {
			failures = errors.Join(failures, err)
			remaining = append(remaining, stopped)
			continue
		}
		var latest marshal.ManualAttempt
		for _, attempt := range attempts {
			if attempt.Stage == stopped.Stage && attempt.TaskID == stopped.TaskID {
				latest = attempt
				break
			}
		}
		// A build stopped during admission may never have created its
		// attempt. Wait for the old admission to exit before trying again.
		if stopped.Started.IsZero() && latest.RequestID != stopped.RequestID {
			if namedStartingBuild(w.startingManualBuilds(nil), stopped.TaskID) != nil {
				remaining = append(remaining, stopped)
				failures = errors.Join(failures, fmt.Errorf("Manual build of %s is still stopping", stopped.TaskID))
				continue
			}
			if !latest.Started.IsZero() {
				continue
			}
		} else if latest.RequestID != stopped.RequestID {
			continue
		} else if latest.Finished.IsZero() {
			remaining = append(remaining, stopped)
			failures = errors.Join(failures, fmt.Errorf("Manual %s is still stopping", stopped.Stage))
			continue
		} else if latest.Outcome != "stopped by owner" {
			continue
		}
		record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), stopped.RunID)
		if err != nil {
			failures = errors.Join(failures, err)
			remaining = append(remaining, stopped)
			continue
		}
		if record.Value.State == marshal.Closed || record.Value.State == marshal.Drafting || record.Value.State == marshal.AwaitingUser {
			continue
		}
		digest := "" // the task as it is read here, whatever other tasks do meanwhile
		if stopped.TaskID != "" {
			i := manualTaskIndex(record.Value, stopped.TaskID)
			if i < 0 || stopped.Stage == "build" && record.Value.Tasks[i].State != marshal.Queued ||
				stopped.Stage == "review" && record.Value.Tasks[i].State != marshal.HandedIn {
				continue
			}
			digest = app.TaskCommandDigest(record.Value.Tasks[i])
		}
		staged := w.workers.start(context.WithoutCancel(ctx), &w.commandWG, func(bg context.Context) {
			var reply string
			var err error
			if w.executionClient != nil && w.executionHost == nil {
				result, submitErr := w.submitManualPlanning(bg, app.CommandEnvelope{
					ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: stopped.RunID,
					ExpectedVersion: record.Revision, IdempotencyKey: uuid.NewString(),
				}, stopped.Stage, stopped.TaskID, digest)
				reply, err = result.Text, submitErr
			} else if owner, ownerErr := w.manualOwner(bg); ownerErr == nil {
				if stopped.Stage == "review" {
					owner = app.WithManualReviewTarget(owner, digest)
				} else {
					owner = app.WithManualTaskTarget(owner, digest)
				}
				reply, err = w.runManualRunStage(owner, stopped.RunID, record.Revision, stopped.Stage, stopped.TaskID)
			} else {
				err = ownerErr
			}
			if err != nil {
				h.workControlMu.Lock()
				h.stoppedManual = append(h.stoppedManual, stopped)
				h.workControlMu.Unlock()
			}
			w.recordCommandResult("/continue", reply, err)
		})
		if staged {
			started++
		} else {
			remaining = append(remaining, stopped)
			failures = errors.Join(failures, errors.New("the workspace is closed"))
		}
	}
	h.stoppedManual = remaining
	if failures != nil {
		return "", failures
	}
	return fmt.Sprintf("Continuing %d interrupted Manual steps.", started), nil
}
