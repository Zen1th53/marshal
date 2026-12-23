package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// manualRefusal is a Manual build that did not start: the Board names its
// reason on the task and on the From-you line until the task builds, and
// check is the provider whose check would let it start ("" for none).
type manualRefusal struct {
	runID, task, reason, check string
	// started is set when the worker had started and the build stopped
	// later; otherwise the build never started.
	started bool
	failed  bool
	// paused is set while the refusal stands with a pause for the Git
	// identity. It ends with that pause, on whatever surface it was continued.
	paused     bool
	dependency bool
	cause      error
	at         time.Time
}

// noteManualRefusal remembers why task's build did not start and tells the
// owner: Activity has the whole reason, the Board the short one, y the fix.
func (w *Workspace) noteManualRefusal(runID, task string, started bool, err error) {
	if err == nil {
		return
	}
	message := strings.TrimSpace(err.Error())
	lower := strings.ToLower(message)
	var failure *app.ManualBuildFailure
	failed := errors.As(err, &failure)
	failureReason := ""
	if failed {
		failureReason = failure.Reason
	} else if marshal.ManualSafeguardsOptional {
		failureReason, failed = strings.CutPrefix(message, task+" build failed: ")
	}
	// A provider that was not checked is no step for the owner: MARSHAL
	// checks it itself when the build first uses it, and says so in the
	// refusal's own words when it could not.
	check := ""
	// Execution-host receipts can carry a build outcome as plain text.
	started = started || failed || strings.HasPrefix(lower, "the worker stopped without changes") ||
		strings.HasPrefix(lower, "the hand-in of ") && strings.Contains(lower, " was not kept")
	var admission *app.DispatchAdmissionError
	dependency := (errors.As(err, &admission) && admission.Admission.Code == app.AdmissionDependencyUnmerged) ||
		strings.HasPrefix(lower, "dependency is not merged")
	reason := manualRefusalShort(err, check)
	if started {
		reason = buildEndReason(message)
	}
	if failed {
		reason = w.redactedLabel(redaction.Private(buildFailureText(failureReason)))
	}
	w.manualRefused.Store(&manualRefusal{
		runID: runID, task: task, reason: reason, check: check, started: started,
		failed: failed, dependency: dependency, cause: err, at: time.Now(),
	})
	if check != "" {
		w.firstUse.mu.Lock()
		w.firstUse.needCheck = check
		w.firstUse.mu.Unlock()
	}
	w.logTUIError("Manual build "+task, err)
	if failed {
		// A recorded return already supplies the Activity row. Text-only
		// receipts come from an execution host that handled the outcome.
		if failure != nil && !failure.Recorded {
			w.RecordActivity(task + " build failed: " + reason)
		}
	} else if started {
		// A build that ran and whose hand-in was not kept says why where
		// the owner reads, not only in the log.
		w.RecordActivity(task + " build ended without a kept hand-in: " + strings.Join(strings.Fields(message), " "))
	}
	w.requestRepaint()
}

// clearManualRefusal forgets task's refusal once its build starts.
func (w *Workspace) clearManualRefusal(runID, task string) {
	if cur := w.manualRefused.Load(); cur != nil && cur.runID == runID && cur.task == task {
		w.manualRefused.CompareAndSwap(cur, nil)
	}
}

// manualRefusalShort is a refusal in a few words, for a Board line.
func manualRefusalShort(err error, check string) string {
	var unchecked *app.ProviderNotCheckedError
	switch {
	case errors.As(err, &unchecked) && unchecked.CheckFailed != nil:
		return unchecked.Provider + " could not be checked"
	case check != "":
		return check + " is not checked yet"
	}
	text, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	if i := strings.Index(text, ". "); i > 0 {
		text = text[:i]
	}
	return strings.TrimSuffix(text, ".")
}

// manualTurn is the owner's next step in a Manual run in which nothing runs:
// step is build, review, merge, check or close; task is "" for a run-wide
// step. refused and check carry the last refusal of the task's build.
type manualTurn struct {
	runID, task, step string
	refused, check    string
	stopped           bool
	failed            bool
	// broken is the one line "order-N does not compile: ..." when the
	// task's hand-in failed Marshal's own build gate: no merge is offered.
	broken string
	// buildNote is the gate's line that does not refuse the merge (could not
	// check that it compiles, or the project did not build before either), and
	// the owner's files that are not in the hand-in.
	buildNote string
	// Only checkFailed replaces the action. Advice about an omitted check
	// stays visible while the owner can still review or merge.
	checkFailed, checkLine, checkAdvice string
	// built marks a merge step on a hand-in nobody reviewed (default
	// edition): the merge accepts and delivers it.
	built        bool
	mergeWarning string
	unreviewed   string
	reviewDigest string
	// returned says, on a build step, that the owner sent the hand-in back
	// and what he asked for.
	returned string
	// notDelivered says, on the close step, why the last delivery stopped.
	notDelivered string
	// otherOpen marks a run with another task still unmerged: merging this
	// one lands on the run's integration branch, not yet the owner's.
	otherOpen bool
	// cut is set when the task's last build ended with its Marshal; cutOff
	// says what is left. Turns are compared by value, so no pointer here.
	cut    bool
	cutOff vm.CutOff
	// afterPause marks an owner command that can resolve the task pause.
	afterPause bool
}

// ask is the From-you line for the step and its check outcome.
func (t *manualTurn) ask() string {
	line := t.askBase()
	if t.checkAdvice != "" {
		line = t.checkAdvice
	}
	if t.buildNote != "" && t.broken == "" {
		line += "; " + t.buildNote
	}
	ready := t.broken == "" && t.checkFailed == "" && t.checkAdvice == "" && t.refused == "" && !t.failed
	if ready && t.checkLine != "" && !t.saysBuilt() {
		// Said right after "is built" when the line says it; after the line
		// otherwise (accepted, review advice).
		line += t.checkSuffix()
	}
	if t.unreviewed != "" {
		if t.broken == "" && t.checkFailed == "" && t.checkAdvice == "" && t.mergeWarning == "" {
			line = t.task + t.checkSuffix()
			if t.buildNote != "" {
				line += " · " + t.buildNote
			}
		}
		return t.unreviewed + " · " + line
	}
	if ready && t.step == "merge" && t.task != "" {
		if marshal.ManualSafeguardsOptional {
			line += " · say “merge " + t.task + "” in chat"
		} else {
			line += " · type /marshal merge " + t.task
		}
	}
	return line
}

// saysBuilt reports that askBase words the step as "<task> is built ...", where
// the check outcome goes right after "is built".
func (t *manualTurn) saysBuilt() bool {
	return t.refused == "" && !t.failed && t.broken == "" && t.checkFailed == "" &&
		(t.step == "review" || t.step == "merge" && t.mergeWarning == "" && t.built)
}

func (t *manualTurn) askBase() string {
	switch {
	case t.broken != "":
		return t.broken
	case t.checkFailed != "":
		return t.checkFailed
	case t.failed:
		return t.task + " build failed: " + t.refused
	case t.refused != "" && t.stopped:
		if limit := buildLimitReached(t.refused); limit != "" {
			return limit + ": build it again"
		}
		return t.task + " build ended without a result: " + t.refused
	case t.refused != "":
		return t.task + " build did not start: " + t.refused
	case t.step == "build" && t.cut:
		return t.cutOff.Ask(t.task)
	case t.step == "build" && t.returned != "":
		return t.returned + " Build it again"
	case t.step == "build":
		return t.task + " is ready to build"
	case t.step == "review":
		return t.task + " is built" + t.checkSuffix() + ": review it"
	case t.step == "merge" && t.mergeWarning != "":
		return t.task + " waits for your merge · " + t.mergeWarning
	case t.step == "merge" && t.built:
		merge := "merge it"
		if marshal.ManualSafeguardsOptional {
			merge = t.mergeAction()
		}
		return t.task + " is built" + t.checkSuffix() + ": " + merge + " (a review first is optional)"
	case t.step == "merge":
		if marshal.ManualSafeguardsOptional {
			return t.task + " is accepted: " + t.mergeAction()
		}
		return t.task + " is accepted: merge it"
	case t.step == "check":
		return "every task is merged: run the final check"
	}
	if t.notDelivered != "" {
		return "every task is merged, but not on your branch yet: " + t.notDelivered
	}
	return "every task is merged: close the run to deliver it"
}

func (t *manualTurn) mergeAction() string {
	if t.otherOpen {
		return app.ManualMergeAction + " (delivery follows the last task's merge)"
	}
	return app.ManualMergeAction
}

// label is y's action for the step.
func (t *manualTurn) label() string {
	if t.unreviewed != "" && t.broken == "" && t.checkFailed == "" {
		if t.step == "merge" {
			return "Merge without a review"
		}
		return "Review again"
	}
	if t.broken != "" {
		return "send back or drop " + t.task
	}
	if t.checkFailed != "" {
		return "show check advice for " + t.task
	}
	if t.task == "" {
		if t.step == "check" {
			return "run the final check"
		}
		return "close the run"
	}
	return t.step + " " + t.task
}

// waiting is the task row's reason while the step is the owner's.
func (t *manualTurn) waiting() string {
	if t.unreviewed != "" {
		return t.ask()
	}
	if t.broken != "" {
		return t.ask() + ": " + marshal.DoesNotCompileAction(t.task)
	}
	if t.checkFailed != "" {
		return t.checkFailed
	}
	if t.failed {
		return t.ask()
	}
	if t.refused != "" && t.stopped {
		return "build ended without a result: " + t.refused + " · y builds it again"
	}
	if t.refused != "" {
		return "build did not start: " + t.refused
	}
	if t.step == "build" && t.cut {
		return t.cutOff.Label()
	}
	if t.step == "merge" && t.mergeWarning != "" || t.step == "build" && t.returned != "" {
		return t.ask()
	}
	if t.step == "merge" && marshal.ManualSafeguardsOptional {
		return "waits for you: merge it" + t.checkSuffix()
	}
	return "waits for you: " + t.label() + t.checkSuffix()
}

// checkSuffix is how the task's check ended, after the step it waits for: the
// same words as the chat line.
func (t *manualTurn) checkSuffix() string {
	if t.checkLine == "" || (t.step != "merge" && t.step != "review") {
		return ""
	}
	return " · " + t.checkLine
}

// manualTurnNow is the owner's next step in run, nil while anything runs or
// the run is not a Manual run waiting for a command. It reads memory only,
// so the Board may call it on every frame.
func (w *Workspace) manualTurnNow(runID string, run marshal.Run, v boardVisual) *manualTurn {
	if runID == "" || run.Settings.EffectiveWorkMode() != marshal.WorkModeManual || len(run.Tasks) == 0 {
		return nil
	}
	// A build that stopped because Git had no identity paused the run; the
	// owner's next build clears that pause once the identity is set (the
	// dispatch does it), so y builds the task again in one press.
	pausedMerge := false
	if run.Pause != nil && run.Pause.ResolvesWithOwnerMerge(run.Pause.TaskID) {
		_, pausedMerge = v.manualMerges[run.Pause.TaskID]
	}
	identityPause := run.State == marshal.AwaitingUser && run.Pause != nil && run.Pause.Code == marshal.CodeGitIdentity && run.Pause.TaskID != ""
	switch run.State {
	case marshal.Drafting:
		if !marshal.ManualSafeguardsOptional || run.Process05Bound {
			return nil
		}
	// Merging is where a run waits after a merge while other tasks are
	// still to merge: From you used to say "nothing" there, with accepted
	// tasks waiting for the owner's merge.
	case marshal.Approved, marshal.Dispatching, marshal.Reviewing, marshal.Merging, marshal.Verifying:
	default:
		if !identityPause && !pausedMerge {
			return nil
		}
	}
	if run.Pause != nil && !identityPause && !pausedMerge || v.board.Run.UserPaused || v.liveLanes() > 0 {
		return nil
	}
	if w.manualBuildRunning(runID) || w.manualStage.Load() != nil || w.manualMergeRunning(runID) {
		return nil
	}
	if m := w.marshalLive.Load(); m != nil && (m.running.Load() || m.hostRunning.Load()) {
		return nil
	}
	state := map[string]marshal.TaskState{}
	for _, t := range run.Tasks {
		state[t.PlanTaskID] = t.State
	}
	ready := func(i int, t marshal.Task) bool {
		if t.WaitForTask != "" && state[t.WaitForTask] != marshal.Merged {
			return false
		}
		for _, d := range t.DependsOn {
			if state[d] != marshal.Merged {
				return false
			}
		}
		if run.Process05Bound && !run.Process05Parallel && t.Mode == marshal.Governed {
			return app.EvaluateDispatchAdmission(run, t, i).Allowed
		}
		return true
	}
	var turn *manualTurn
	if identityPause {
		for i, t := range run.Tasks {
			if t.PlanTaskID == run.Pause.TaskID && (t.State == marshal.Queued || t.State == marshal.Returned || t.State == marshal.Reassigned) && ready(i, t) {
				turn = &manualTurn{runID: runID, task: t.PlanTaskID, step: "build", afterPause: true}
			}
		}
		if turn == nil {
			return nil
		}
	}
	steps := []struct {
		step   string
		states []marshal.TaskState
	}{
		{"merge", nil}, // Checked hand-ins are offered before review or rebuild.
		{"review", []marshal.TaskState{marshal.HandedIn}},
		{"merge", []marshal.TaskState{marshal.Accepted}},
		{"build", []marshal.TaskState{marshal.Queued, marshal.Returned, marshal.Reassigned}},
	}
	if marshal.ManualSafeguardsOptional {
		// Review is optional in the default edition: a hand-in's next step
		// is its merge, which delivers it.
		steps[1].step = "merge"
	}
	// A task with a step still running (a review of its hand-in) has no
	// next step yet: "merge it" while its review ran offered to merge a
	// hand-in the review was about to judge (dogfood D10).
	busy := v.board.ManualReviewing
	for _, want := range steps {
		if turn != nil {
			break
		}
		for i, t := range run.Tasks {
			if busy[t.PlanTaskID] {
				continue
			}
			option := v.manualMerges[t.PlanTaskID]
			if want.states == nil {
				if option.Attempt == 0 || option.OwnerReturned && !pausedMerge || pausedMerge && t.PlanTaskID != run.Pause.TaskID {
					continue
				}
			} else if pausedMerge || !slices.Contains(want.states, t.State) || want.step == "build" && !ready(i, t) {
				continue
			}
			open := false
			for _, o := range run.Tasks {
				open = open || o.PlanTaskID != t.PlanTaskID && o.State != marshal.Merged && o.State != marshal.Cancelled
			}
			turn = &manualTurn{runID: runID, task: t.PlanTaskID, step: want.step, afterPause: pausedMerge,
				built: t.State == marshal.HandedIn && want.step == "merge", otherOpen: open}
			if option.OwnerReturned && want.step == "build" {
				turn.returned = option.Warning
			} else {
				turn.mergeWarning = option.Warning
			}
			break
		}
		if turn != nil {
			break
		}
	}
	if turn == nil {
		for _, t := range run.Tasks {
			if t.State != marshal.Merged && t.State != marshal.Cancelled {
				return nil
			}
		}
		turn = &manualTurn{runID: runID, step: "close", notDelivered: v.deliveryStop}
		if !marshal.ManualSafeguardsOptional && run.ManualVerificationCommit == "" {
			turn.step = "check"
		}
		return turn
	}
	if turn.task != "" && (turn.step == "merge" || turn.step == "review") {
		for _, t := range run.Tasks {
			if t.PlanTaskID == turn.task {
				if wait := t.PendingReviewWait(app.MarshalReviewAttempt(t)); wait != nil {
					turn.unreviewed = reviewFailureLine(wait.Description())
					turn.reviewDigest = app.TaskCommandDigest(t)
				}
				if t.OwnerWork != nil {
					turn.buildNote = t.OwnerWork.LeftOut
				}
				if v.manualMerges[t.PlanTaskID].Attempt != 0 {
					turn.checkLine = t.ResultCheckLine()
					break
				}
				turn.broken = t.DoesNotCompile()
				if note := t.BuildNoteLine(); note != "" {
					turn.buildNote = strings.TrimSuffix(note+"; "+turn.buildNote, "; ")
				}
				if turn.broken == "" {
					turn.checkFailed = manualCheckAdvice(t)
					if turn.checkFailed == "" {
						turn.checkLine = t.CheckLine()
						if _, reason := t.CheckStatus(); reason != marshal.CheckSkippedReason {
							turn.checkAdvice = t.CheckNotRunLine()
						}
					}
				}
			}
		}
	}
	if turn.step == "build" {
		turn.cutOff, turn.cut = v.cutOffs[turn.task]
	}
	// A window that outlived its Marshal remembers a lost connection as the
	// build's end; the saved interruption says what happened.
	if r := w.manualRefused.Load(); r != nil && turn.step == "build" && r.runID == runID && r.task == turn.task && !(turn.cut && r.started) {
		if r.dependency {
			// The selected build is ready, so its earlier dependency refusal is settled.
			w.manualRefused.CompareAndSwap(r, nil)
			return turn
		}
		if r.paused && !identityPause {
			w.manualRefused.CompareAndSwap(r, nil)
			return turn
		}
		if identityPause && !r.paused {
			paused := *r
			paused.paused = true
			w.manualRefused.CompareAndSwap(r, &paused)
		}
		turn.refused, turn.check, turn.stopped, turn.failed = r.reason, r.check, r.started, r.failed
		if r.check != "" {
			// A check made since (y, Providers or /harness verify) lets the
			// build start: the refusal no longer applies.
			w.firstUse.mu.Lock()
			pending := strings.EqualFold(w.firstUse.needCheck, r.check)
			w.firstUse.mu.Unlock()
			if !pending {
				turn.refused, turn.check = "", ""
			}
		}
	}
	if end, ok := v.failedBuilds[turn.task]; ok && turn.step == "build" && turn.refused == "" && !turn.cut {
		// Another window, or a Marshal before this one, saw the build end.
		turn.refused, turn.stopped, turn.failed = end.reason, end.started, end.failed
	}
	return turn
}

// manualBuildStartWait is how long a chat order or chat build waits for its
// worker to start, so the Marshal's tool result carries the outcome of
// admission (and of a provider check MARSHAL runs first) rather than a
// promise. chatCallWait shortens it to fit the tool call it answers.
var manualBuildStartWait = 45 * time.Second

func manualBuildStartedReply(taskID string) string {
	return "A worker is building " + taskID + " now; its result appears in the Activity and on the Board." + manualChatOnlyNote + " When the build finishes, " + app.ManualMergeAction + " (" + manualStageCall("merge", taskID) + "). A review first is optional."
}

func manualChatBuildReply(task string, started bool) string {
	if started {
		return manualBuildStartedReply(task)
	}
	return "The build of " + task + " is pending and will start when admitted. Its result appears in the Activity and on the Board." + manualChatOnlyNote
}

// manualChatStageWait is how long a chat stage other than a build waits for
// its result before answering that it still runs. chatCallWait shortens it to
// fit the tool call it answers.
var manualChatStageWait = 40 * time.Second

// chatCallMargin is the part of a chat tool call's deadline kept for writing
// the answer: the "still runs" reply must reach the Marshal before the call
// itself times out.
var chatCallMargin = 5 * time.Second

// chatCallNoDeadlineWait bounds the wait when the call carries no deadline of
// its own (an order the execution host runs for this terminal): the tool call
// that started it still has one.
var chatCallNoDeadlineWait = 20 * time.Second

// chatCallWait is how long a chat order or stage may wait for its outcome
// inside the tool call ctx belongs to: configured, shortened to end
// chatCallMargin before the call's own deadline, so the Marshal always gets
// the "still starting" or "still runs" answer instead of a transport error
// while the stage carries on.
func chatCallWait(ctx context.Context, configured time.Duration) time.Duration {
	wait := min(configured, chatCallNoDeadlineWait)
	if deadline, ok := ctx.Deadline(); ok {
		wait = min(configured, time.Until(deadline)-chatCallMargin)
	}
	return max(wait, 0)
}

// startManualBuild starts task's build (run) in the background and waits
// until its worker starts, the build is refused or wait passes. started is
// false with a nil error when the wait passed with the build still
// starting. Every outcome reaches Activity; a refusal also reaches the Board.
func (w *Workspace) startManualBuild(ctx context.Context, runID, task string, run func(context.Context) (string, error), wait time.Duration) (started bool, err error) {
	var once sync.Once
	var waitOnce sync.Once
	up := make(chan struct{})
	waiting := make(chan struct{})
	done := make(chan error, 1)
	bound := context.WithoutCancel(ctx)
	// abandon withdraws a saved order's build whose wait to start ran out, so
	// it can never start behind the order that goes back to the queue.
	abandon := make(chan struct{})
	var abandoned atomic.Bool
	if !w.startBackground(bound, func(bg context.Context) {
		// The build is stoppable from now on, also before its attempt is
		// recorded: a stop meanwhile cancels it before its worker starts.
		request := strings.ReplaceAll(uuid.NewString(), "-", "")
		bg, cancel := context.WithCancelCause(app.WithManualAttemptRequest(bg, request))
		defer cancel(nil)
		// bg is replaced below while this goroutine waits.
		ended := bg.Done()
		go func() {
			select {
			case <-abandon:
				cancel(errSavedOrderNotStarted)
			case <-ended:
			}
		}()
		starting := w.registerStartingBuild(runID, task, request, cancel)
		defer w.forgetStartingBuild(starting)
		bg = app.WithManualBuildHooks(bg, func() {
			once.Do(func() { close(up) })
			w.clearManualRefusal(runID, task)
		}, nil) // runManualRunStage records the build's notes in Activity.
		bg = app.WithManualBuildQueue(bg, "", func(reason string) {
			waitOnce.Do(func() {
				w.RecordActivity(task + " build is waiting: " + reason)
				close(waiting)
			})
		})
		reply, err := run(bg)
		if err != nil && starting.stopped.Load() {
			// Stopped by the owner while it was still starting.
			reply, err = "Manual build of "+task+" stopped.", nil
		}
		var review *app.ManualReviewWait
		if _, step := app.ManualRunBusyStep(err); step != "" || errors.As(err, &review) {
			done <- err
			return
		}
		if err != nil && abandoned.Load() {
			// Withdrawn before it started: the caller puts the order back.
			done <- err
			return
		}
		if err != nil {
			var failure *app.ManualBuildFailure
			if errors.As(err, &failure) {
				// runManualRunStage already handled this build outcome.
				done <- err
				return
			}
			began := false
			select {
			case <-up:
				began = true
			default:
			}
			if began {
				w.recordActivityFrom(ctx, task+" build ended without a result: "+err.Error())
			} else {
				w.recordActivityFrom(ctx, task+" build did not start: "+err.Error())
			}
			w.noteManualRefusal(runID, task, began, err)
		} else {
			w.recordActivityFrom(ctx, strings.TrimSpace(reply))
		}
		done <- err
	}) {
		return false, errors.New("the workspace is closing; the task is saved, build it with /marshal build " + task)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	// A saved order's build keeps waiting while it waits for capacity: the
	// order is applied only when the build has really started or was refused.
	_, untilStarted := ctx.Value(untilStartedKey{}).(bool)
	waitCh := (<-chan struct{})(waiting)
	for {
		select {
		case <-up:
			return true, nil
		case <-waitCh:
			if !untilStarted {
				return false, nil
			}
			waitCh = nil
		case err := <-done:
			if err != nil {
				return false, err
			}
			return true, nil
		case <-timer.C:
			if untilStarted && withdrawSavedOrder(ctx) {
				// The wait for the build to start ran out: withdraw it and say
				// so, so the saved order stays queued instead of being marked.
				abandoned.Store(true)
				close(abandon)
				select {
				case <-done:
				case <-time.After(30 * time.Second):
				}
				return false, errSavedOrderNotStarted
			}
			return false, nil
		case <-ctx.Done():
			return false, nil
		}
	}
}

// errSavedOrderNotStarted ends the application of a saved order whose wait to
// start ran out: the order is put back in the queue, never applied or refused.
var errSavedOrderNotStarted = errors.New("the saved order did not start in time")

type savedOrderStartedKey struct{}

// The states of a saved order's application: waiting to start, started, or
// withdrawn because its wait to start ran out. Only one of the last two can
// follow the first.
const (
	savedWaiting int32 = iota
	savedStarted
	savedWithdrawn
)

// withdrawSavedOrder withdraws ctx's saved order if it is still waiting to
// start. It reports false for any other context and for work that already
// started, which must then be left alone.
func withdrawSavedOrder(ctx context.Context) bool {
	state, _ := ctx.Value(savedOrderStartedKey{}).(*atomic.Int32)
	return state != nil && state.CompareAndSwap(savedWaiting, savedWithdrawn)
}

type untilStartedKey struct{}

// withUntilStarted marks the application of a saved order: its stage waits
// for its own start or end, not for a chat call's few seconds, because the
// order must not be marked applied (nor applied twice) while it still waits.
func withUntilStarted(ctx context.Context) context.Context {
	return context.WithValue(ctx, untilStartedKey{}, true)
}

// savedOrderWait is how long the application of a saved order waits for its
// stage; only a stop of MARSHAL ends the wait sooner.
const savedOrderWait = 24 * time.Hour

// runManualChatStage runs a non-build stage the owner asked for in chat and
// waits up to wait for its result. done is false when the stage still runs;
// its result then reaches
// Activity and the Board.
func (w *Workspace) runManualChatStage(ctx context.Context, stage string, start func(context.Context) (string, error), wait time.Duration) (reply string, done bool, err error) {
	type result struct {
		reply string
		err   error
	}
	out := make(chan result, 1)
	// late is set once the call stopped waiting: the Marshal's tool result
	// already said the stage still runs, so a failure after that must reach
	// the chat and the error log too, or the owner sees it just stop.
	var late atomic.Bool
	var mu sync.Mutex
	bound := context.WithoutCancel(ctx)
	// A saved order's stage that has not started when the wait runs out is
	// withdrawn, so it cannot start behind the order that goes back to the queue.
	_, untilStarted := ctx.Value(untilStartedKey{}).(bool)
	var withdraw context.CancelFunc
	var withdrawn atomic.Bool
	if untilStarted {
		bound, withdraw = context.WithCancel(bound)
	}
	if !w.startBackground(bound, func(bg context.Context) {
		reply, err := start(app.WithMarshalChatOrder(bg))
		if withdraw != nil {
			defer withdraw()
		}
		mu.Lock()
		defer mu.Unlock()
		if _, step := app.ManualRunBusyStep(err); step != "" || err != nil && withdrawn.Load() {
			out <- result{reply, err}
			return
		}
		if err != nil {
			plain := manualPlainError(err)
			chatCtx := app.WithMarshalChatOrder(ctx)
			w.recordActivityFrom(chatCtx, "MARSHAL "+stage+" stopped: "+plain.Error())
			w.logTUIError("MARSHAL "+stage+" (from the Marshal chat)", err)
			if marshal.ManualSafeguardsOptional && stage == "tasks" {
				w.memoryAnswer(textForSource(sourceOfContext(chatCtx), plain.Error()), true)
			}
			if late.Load() {
				w.tellMarshal(marshalNotePrefix + "MARSHAL " + stage + " stopped: " + textForSource(sourceOfContext(chatCtx), plain.Error()) + " Tell the owner this reason; nothing was saved by this " + stage + ".")
			}
		} else {
			w.recordActivityFrom(ctx, strings.TrimSpace(reply))
			if late.Load() {
				w.tellMarshal(marshalNotePrefix + "MARSHAL " + stage + " finished: " + strings.TrimSpace(reply) + " Tell the owner; start nothing else unless the owner orders it.")
			}
		}
		out <- result{reply, err}
	}) {
		return "", false, errors.New("the workspace is closing")
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case r := <-out:
		return r.reply, true, r.err
	case <-timer.C:
	case <-ctx.Done():
	}
	if untilStarted && ctx.Err() == nil && withdrawSavedOrder(ctx) {
		// Still waiting to start when the wait ran out: withdraw it and say so,
		// so the saved order stays queued instead of being marked.
		withdrawn.Store(true)
		withdraw()
		select {
		case <-out:
		case <-time.After(30 * time.Second):
		}
		return "", false, errSavedOrderNotStarted
	}
	mu.Lock()
	defer mu.Unlock()
	select {
	case r := <-out:
		// It finished while the wait ended: report it here.
		return r.reply, true, r.err
	default:
	}
	late.Store(true)
	return "", false, nil
}

// manualTaskWaiting is why a task of a Manual run waits, nil for any other
// run or a task that runs or is done. In Manual mode nothing starts by
// itself, so a task that can move waits for the owner's command; the Board
// names that command (and a refused build's reason), never "unknown".
func manualTaskWaiting(in flowIn, t boardmodel.TaskRow, deps []string, state map[string]boardmodel.TaskState) *vm.Waiting {
	if in.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return nil
	}
	wait := manualTaskWaitReason(in, t, deps, state)
	if wait != nil {
		for _, task := range in.run.Tasks {
			note := task.HandInNote
			if task.PlanTaskID == t.ID && (strings.Contains(note, " was not allowed to ") || strings.Contains(note, "could not run this compound command")) && !strings.Contains(wait.Label, note) {
				wait.Label = note + "; " + wait.Label
			}
		}
	}
	return wait
}

func manualTaskWaitReason(in flowIn, t boardmodel.TaskRow, deps []string, state map[string]boardmodel.TaskState) *vm.Waiting {
	if turn := in.manualTurn; turn != nil && turn.task == t.ID {
		inspect := "/marshal " + turn.step + " " + t.ID
		if turn.broken != "" || turn.checkFailed != "" {
			inspect = "" // nothing to merge: send it back or drop it
		}
		if turn.cut && turn.refused == "" {
			inspect = "" // the Web shows an order to run instead of the reason
		}
		return &vm.Waiting{Code: vm.WaitOwner, Label: turn.waiting(), Source: "run", Inspect: inspect}
	}
	if in.v.board.ManualReviewing[t.ID] {
		return nil
	}
	if option := in.v.manualMerges[t.ID]; option.Offered() {
		turn := manualTurn{task: t.ID, step: "merge", mergeWarning: option.Warning}
		for _, rt := range in.run.Tasks {
			if rt.PlanTaskID == t.ID {
				turn.checkLine = rt.ResultCheckLine()
				break
			}
		}
		return &vm.Waiting{Code: vm.WaitOwner, Label: turn.waiting(), Source: "run", Inspect: "/marshal merge " + t.ID}
	}
	if t.State == boardmodel.TaskReview || t.State == boardmodel.TaskAccepted {
		for _, rt := range in.run.Tasks {
			if rt.PlanTaskID == t.ID && rt.DoesNotCompile() != "" {
				return &vm.Waiting{Code: vm.WaitOwner, Label: rt.DoesNotCompile() + ": " + marshal.DoesNotCompileAction(t.ID), Source: "run"}
			}
			if rt.PlanTaskID == t.ID {
				if advice := manualCheckAdvice(rt); advice != "" {
					return &vm.Waiting{Code: vm.WaitOwner, Label: advice, Source: "run"}
				}
			}
		}
	}
	if c, ok := in.v.cutOffs[t.ID]; ok && (t.State == boardmodel.TaskQueued || t.State == boardmodel.TaskWorking && c.Unsure && !in.v.board.Live(t.ID)) {
		code := vm.WaitOwner
		if c.Unsure {
			code = vm.WaitUnknown
		}
		return &vm.Waiting{Code: code, Label: c.Label(), Source: "run"}
	}
	stop := in.manualStop
	if end, ok := in.v.failedBuilds[t.ID]; ok && (stop == nil || stop.task != t.ID) {
		stop = &end
	}
	if stop != nil && stop.task == t.ID && (t.State == boardmodel.TaskQueued || t.State == boardmodel.TaskRework) {
		if stop.failed {
			return &vm.Waiting{Code: vm.WaitOwner, Label: t.ID + " build failed: " + stop.reason, Source: "run"}
		}
		return &vm.Waiting{Code: vm.WaitOwner, Label: "build ended without a result: " + stop.reason, Source: "run", Inspect: "/marshal build " + t.ID}
	}
	step := ""
	switch t.State {
	case boardmodel.TaskQueued, boardmodel.TaskRework:
		if len(openDeps(deps, state)) > 0 {
			return nil
		}
		step = "build"
	case boardmodel.TaskReview:
		for _, l := range in.v.board.Lanes {
			if l.TaskID == t.ID && l.State == boardmodel.LaneReview {
				return nil
			}
		}
		step = "review"
		if marshal.ManualSafeguardsOptional {
			step = "merge" // the merge accepts and delivers it; review is optional
		}
	case boardmodel.TaskAccepted:
		step = "merge"
	default:
		return nil
	}
	label := (&manualTurn{task: t.ID, step: step}).waiting()
	if note := manualHandInNote(in.run, t.ID); strings.Contains(note, t.ID+" build failed: ") {
		label = note
	} else if note != "" && step != "build" {
		// A hand-in the worker could not test, or with nothing in it, is
		// not shown as plainly built.
		label = "handed in, but " + note + "; " + label
		if passed := manualOwnerCheckPassed(in.run, t.ID); passed != "" {
			label = passed + "; " + label
		}
	} else if passed := manualOwnerCheckPassed(in.run, t.ID); passed != "" && step != "build" {
		label = passed + "; " + label
	}
	return &vm.Waiting{Code: vm.WaitOwner, Label: label, Source: "run", Inspect: "/marshal " + step + " " + t.ID}
}

// ownerCheckProblem is the line about the owner's check on the task's result
// when it is not (yet) a pass: still running, failed, or could not run.
func ownerCheckProblem(t marshal.Task) string {
	if !t.CheckNotPassed() {
		return ""
	}
	return t.CheckLine()
}

// manualOwnerCheckPassed is the line that the check passed on the task's
// result, or "".
func manualOwnerCheckPassed(run marshal.Run, task string) string {
	for _, t := range run.Tasks {
		if t.PlanTaskID == task && t.CheckPassed() {
			return t.CheckLine()
		}
	}
	return ""
}

func buildFailureText(reason string) string {
	if strings.Contains(reason, " was not allowed to ") {
		return reason
	}
	return firstLine(reason)
}

// manualHandInNote is what the task's latest hand-in lacks, from the run.
func manualHandInNote(run marshal.Run, task string) string {
	for _, t := range run.Tasks {
		if t.PlanTaskID == task {
			var note string // Marshal's own lines first: the worker's note is secondary.
			for _, n := range []string{t.BuildNoteLine(), ownerCheckProblem(t), t.HandInNote} {
				if n != "" && note != "" {
					note += "; " + n
				} else if n != "" {
					note = n
				}
			}
			return note
		}
	}
	return ""
}

// runManualTurn is y on a Manual run's next command: the same command the
// owner could type on the Board.
func (w *Workspace) runManualTurn(ctx context.Context, t *manualTurn) {
	if t == nil {
		return
	}
	if t.broken != "" {
		// Nothing to merge: say the same line again instead of a command.
		w.RecordActivity(t.ask() + ": " + marshal.DoesNotCompileAction(t.task))
		return
	}
	if t.checkFailed != "" {
		w.RecordActivity(t.checkFailed)
		return
	}
	var args []string
	cmd := "/marshal " + t.step
	if t.task != "" {
		args = []string{t.task}
		cmd += " " + t.task
	}
	if t.step == "close" {
		w.setOutput("closing the run…", false)
	}
	w.runCommandFunc(ctx, cmd, func(ctx context.Context) (string, error) {
		reply, err := w.manualRunCommandFor(ctx, t.runID, t.step, args)
		if err != nil && t.step == "close" {
			// Generic command errors can hide the delivery refusal behind
			// a log pointer. Keep the cause and show the owner's reason.
			err = plainSentence(w.redactedLabel(redaction.Private(err.Error())), err)
		}
		return reply, err
	})
}

// doesNotCompileWord is the task row's state word for a hand-in that failed
// Marshal's compile gate: nothing is offered for merge, the call is the owner's.
const doesNotCompileWord = "does not compile · your call"

// checkFailedWord is the task row's state word for a hand-in whose check
// failed: nothing is offered for merge, the call is the owner's.
const checkFailedWord = "check failed · your call"

// checkNotRunWord marks a hand-in without a check verdict.
const checkNotRunWord = "check not run · your call"

// brokenAsk is the From-you and Inbox line for a hand-in that does not
// compile: the gate's line, then that the call is the owner's. The task row
// keeps the full commands.
func brokenAsk(line string) string {
	return line + " · your call: send it back or drop it"
}

// Only a failed check or a merge refusal replaces the normal action.
func manualCheckAdvice(t marshal.Task) string {
	return firstSet(t.CheckFailedLine(), t.CheckMergeRefusedLine())
}

// mergeWaits follows the ID of a task whose hand-in can be merged after the
// one that is asked about.
const mergeWaits = " waits for your merge"

// manualInboxAsks lists the hand-ins that need the owner to act.
func manualInboxAsks(run marshal.Run, turn *manualTurn) []string {
	var asks []string
	if turn != nil && turn.step == "merge" {
		if turn.broken == "" {
			asks = append(asks, turn.ask())
		}
		for _, task := range run.Tasks {
			if manualCheckAdvice(task) != "" {
				continue // listed below with the other checks that are not offered for merge
			}
			if task.PlanTaskID == turn.task || task.DoesNotCompile() != "" {
				continue
			}
			if task.State == marshal.Accepted || (marshal.ManualSafeguardsOptional && task.State == marshal.HandedIn) {
				ask := task.PlanTaskID + mergeWaits
				if wait := task.PendingReviewWait(app.MarshalReviewAttempt(task)); wait != nil {
					ask = reviewFailureLine(wait.Description()) + " · " + task.PlanTaskID
				}
				if line := ownerCheckProblem(task); line != "" {
					ask += " · " + line
				}
				asks = append(asks, ask)
			}
		}
	}
	for _, task := range manualBrokenTasks(run) {
		asks = append(asks, brokenAsk(task.DoesNotCompile()))
	}
	for _, task := range manualCheckRows(run, turn) {
		asks = append(asks, manualCheckAdvice(task))
	}
	return asks
}

// manualCheckRows is the hand-ins whose check has an inbox row of its own: all
// of manualCheckFailedTasks but the one the turn's own ask already speaks of.
func manualCheckRows(run marshal.Run, turn *manualTurn) []marshal.Task {
	tasks := manualCheckFailedTasks(run)
	if turn == nil || turn.checkFailed == "" {
		return tasks
	}
	return slices.DeleteFunc(tasks, func(t marshal.Task) bool { return t.PlanTaskID == turn.task })
}

// manualCheckFailedTasks lists Manual hand-ins whose checks failed or did not run.
func manualCheckFailedTasks(run marshal.Run) []marshal.Task {
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual || run.State == marshal.Closed || run.State == "" {
		return nil
	}
	var out []marshal.Task
	for _, t := range run.Tasks {
		if t.DoesNotCompile() == "" && manualCheckAdvice(t) != "" {
			out = append(out, t)
		}
	}
	return out
}

// manualBrokenTasks is the hand-ins of a Manual run that do not compile. Each
// waits for the owner (send back or drop), so each counts in the inbox.
func manualBrokenTasks(run marshal.Run) []marshal.Task {
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual || run.State == marshal.Closed || run.State == "" {
		return nil
	}
	var out []marshal.Task
	for _, t := range run.Tasks {
		if t.DoesNotCompile() != "" {
			out = append(out, t)
		}
	}
	return out
}
