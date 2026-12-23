package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/verification"
)

// A default-edition Manual draft can execute directly with native workers.
func standaloneManualRun(run marshal.Run) bool {
	return run.StandaloneManual()
}

// standaloneManualTurnKey marks the model turns of one stage of a standalone
// Manual run (review, cross-review, final check). Such a run was approved
// from the owner's own order with no project contract, so its read-only
// review turns judge the task against the order's acceptance criteria
// instead of waiting for an architecture nobody asked for. Only
// ManualRunStage sets it; it grants no worker authority.
type standaloneManualTurnKey struct{}

func withStandaloneManualTurn(ctx context.Context) context.Context {
	return context.WithValue(ctx, standaloneManualTurnKey{}, true)
}

func standaloneManualTurn(ctx context.Context) bool {
	on, _ := ctx.Value(standaloneManualTurnKey{}).(bool)
	return on && marshal.ManualSafeguardsOptional
}

type advisoryReviewKey struct{}

// withAdvisoryReview marks a review whose verdict is advice to the owner:
// it pauses nothing, leaves a hand-in mergeable, and copies the review to out.
// Only ManualRunStage sets it.
func withAdvisoryReview(ctx context.Context, out *marshal.Review) context.Context {
	return context.WithValue(ctx, advisoryReviewKey{}, out)
}

func advisoryReview(ctx context.Context) *marshal.Review {
	out, _ := ctx.Value(advisoryReviewKey{}).(*marshal.Review)
	return out
}

// manualBuildKey carries the caller's hooks into a Manual build: started is
// called once the worker is dispatched, note with each step worth telling
// the owner.
type manualBuildKey struct{}

type manualBuildHooks struct {
	started func()
	note    func(string)
}

// WithManualBuildHooks lets the caller of a Manual build learn when its
// worker started (so a chat order can answer only then, with the real
// outcome of admission) and what the build did first. Either may be nil.
// Hooks already on ctx still run, before these.
func WithManualBuildHooks(ctx context.Context, started func(), note func(string)) context.Context {
	prev := manualBuildHooksOf(ctx)
	h := manualBuildHooks{started: started, note: note}
	if prev.started != nil && started != nil {
		h.started = func() { prev.started(); started() }
	} else if started == nil {
		h.started = prev.started
	}
	if prev.note != nil && note != nil {
		h.note = func(text string) { prev.note(text); note(text) }
	} else if note == nil {
		h.note = prev.note
	}
	return context.WithValue(ctx, manualBuildKey{}, h)
}

type mergeRefusalHookKey struct{}

// WithMergeRefusalHook has a Manual merge that is refused pass the one-line
// refusal ("order-4 not merged: its check failed: AssertionError") to fn, so
// the surface that asked can show it beside the whole answer. The task is the original hand-in.
func WithMergeRefusalHook(ctx context.Context, fn func(line string, task marshal.Task)) context.Context {
	return context.WithValue(ctx, mergeRefusalHookKey{}, fn)
}

// onceManualBuildNotes passes each distinct note of one build to the
// caller once, however many admission passes the build makes.
func onceManualBuildNotes(ctx context.Context) context.Context {
	h := manualBuildHooksOf(ctx)
	if h.note == nil {
		return ctx
	}
	var mu sync.Mutex
	seen := map[string]bool{}
	note := h.note
	h.note = func(text string) {
		mu.Lock()
		dup := seen[text]
		seen[text] = true
		mu.Unlock()
		if !dup {
			note(text)
		}
	}
	return context.WithValue(ctx, manualBuildKey{}, h)
}

func manualBuildHooksOf(ctx context.Context) manualBuildHooks {
	h, _ := ctx.Value(manualBuildKey{}).(manualBuildHooks)
	return h
}

// manualRunGoal is the goal a standalone Manual run was planned from, for a
// run whose goal is no longer the active one: it must still be this
// project's goal and not cancelled.
func (r *Runtime) manualRunGoal(ctx context.Context, p plan.ExecutionPlan) (model.GoalContract, error) {
	goal, err := r.store.GetGoalContract(ctx, p.Goal.GoalID, p.Goal.Revision)
	if err != nil {
		return model.GoalContract{}, err
	}
	if goal.ProjectID != r.ProjectIdentity() {
		return model.GoalContract{}, model.ErrUnauthorized
	}
	if goal.Confirmation == model.ConfirmationCancelled {
		return model.GoalContract{}, model.ErrGoalConflict
	}
	return goal, nil
}

type manualSkipChecksKey struct{}

func skipManualChecks(ctx context.Context, run marshal.Run) bool {
	skip, _ := ctx.Value(manualSkipChecksKey{}).(bool)
	return marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && skip
}

// MarshalChatOrderVia names, in a stage's record, that the Marshal chat ran
// it on the owner's chat order rather than the owner running it directly.
const MarshalChatOrderVia = "marshal-chat on owner order"

type marshalChatOrderKey struct{}

// WithMarshalChatOrder marks ctx as a stage the Marshal chat runs on the
// owner's chat order. It grants nothing; it only labels the record.
func WithMarshalChatOrder(ctx context.Context) context.Context {
	return context.WithValue(ctx, marshalChatOrderKey{}, true)
}

// IsMarshalChatOrder reports whether the owner requested this step in chat.
func IsMarshalChatOrder(ctx context.Context) bool {
	on, _ := ctx.Value(marshalChatOrderKey{}).(bool)
	return on
}

type marshalChatMergeOrderKey struct{}

var ErrMarshalChatMergeOrder = errors.New("Merge needs your own command.")

// MarshalChatMergeRefusal gives the owner the exact order for a refused task.
func MarshalChatMergeRefusal(taskID string) error {
	if taskID == "" {
		taskID = "<task>"
	}
	return fmt.Errorf("%w Type merge %s in chat or /marshal merge %s in the terminal.", ErrMarshalChatMergeOrder, taskID, taskID)
}

// MarshalChatMergeTarget is one run and task the owner explicitly named.
type MarshalChatMergeTarget struct {
	RunID  string
	TaskID string
}

// WithMarshalChatMergeOrder carries the run and task bound to an explicit
// merge in the owner's live chat turn. A saved proposal carries no such binding.
func WithMarshalChatMergeOrder(ctx context.Context, runID, taskID string) context.Context {
	return WithMarshalChatMergeOrders(ctx, MarshalChatMergeTarget{RunID: runID, TaskID: taskID})
}

// WithMarshalChatMergeOrders binds all explicit merge targets in one owner order.
func WithMarshalChatMergeOrders(ctx context.Context, targets ...MarshalChatMergeTarget) context.Context {
	return context.WithValue(WithMarshalChatOrder(ctx), marshalChatMergeOrderKey{}, slices.Clone(targets))
}

// CheckMarshalChatMergeOrder checks the owner binding at both command entry points.
func CheckMarshalChatMergeOrder(ctx context.Context, runID, taskID string) error {
	targets, _ := ctx.Value(marshalChatMergeOrderKey{}).([]MarshalChatMergeTarget)
	if IsMarshalChatOrder(ctx) && (runID == "" || taskID == "" ||
		!slices.Contains(targets, MarshalChatMergeTarget{RunID: runID, TaskID: taskID})) {
		return MarshalChatMergeRefusal(taskID)
	}
	return nil
}

type manualReviewTargetKey struct{}

// ManualReviewTarget returns the binding carried by a queued review command.
func ManualReviewTarget(ctx context.Context) string {
	digest, _ := ctx.Value(manualReviewTargetKey{}).(string)
	return digest
}

// WithManualReviewTarget binds a queued review to the displayed hand-in.
func WithManualReviewTarget(ctx context.Context, digest string) context.Context {
	return context.WithValue(ctx, manualReviewTargetKey{}, digest)
}

type manualTaskTargetKey struct{}

// WithManualTaskTarget binds a Manual stage to the task the client saw when
// the owner gave the order. Tasks of one run move at the same time: another
// task's change does not concern the order, a change of this task refuses it.
func WithManualTaskTarget(ctx context.Context, digest string) context.Context {
	return context.WithValue(ctx, manualTaskTargetKey{}, digest)
}

// ManualTaskTarget is the task WithManualTaskTarget bound the stage to, or "".
func ManualTaskTarget(ctx context.Context) string {
	digest, _ := ctx.Value(manualTaskTargetKey{}).(string)
	return digest
}

// manualTaskChangedError refuses an order whose own task is no longer the one
// the owner saw. It is a conflict in the words of the owner.
type manualTaskChangedError struct{ taskID string }

func (e *manualTaskChangedError) Error() string {
	return "task " + e.taskID + " changed after you gave this order, so nothing was done. Look at the task as it is now and give the order again"
}

func (e *manualTaskChangedError) Unwrap() error { return model.ErrConflict }

// manualTaskStands reports whether task is still the one the order was given
// for. A review that accepted the same hand-in meanwhile does not change what
// a merge takes in.
func manualTaskStands(stage string, task marshal.Task, seen string) bool {
	return TaskCommandDigest(task) == seen || stage == "merge" && TaskCommandDigest(task.HandInSnapshot()) == seen
}

type manualBuildQueueKey struct{}
type manualBuildOrderKey struct{}

// WithManualBuildOrder marks a build ordered directly, so its caller can
// save it if a running step takes the writer before it does.
func WithManualBuildOrder(ctx context.Context) context.Context {
	return context.WithValue(ctx, manualBuildOrderKey{}, true)
}

type manualBuildQueue struct {
	digest  string
	waiting func(string)
}

// WithManualBuildQueue binds a chat build to the task the owner ordered and
// lets its caller acknowledge the build while admission is pending.
func WithManualBuildQueue(ctx context.Context, digest string, waiting func(string)) context.Context {
	binding, _ := ctx.Value(manualBuildQueueKey{}).(manualBuildQueue)
	if digest != "" {
		binding.digest = digest
	}
	if waiting != nil {
		binding.waiting = waiting
	}
	return context.WithValue(ctx, manualBuildQueueKey{}, binding)
}

func (q manualBuildQueue) notify(reason string) {
	if q.waiting != nil {
		q.waiting(reason)
	}
}

type manualBuildCapacityWait struct {
	*DispatchAdmissionError
	digest string
}

// Wait outside the run writer so active builds can hand in. Admission and
// authorization are checked again under the writer before a worker starts.
func (s *MarshalService) waitManualBuildCapacity(ctx context.Context, runID, taskID string, wait *manualBuildCapacityWait) (int64, error) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return 0, context.Cause(ctx)
		case <-tick.C:
		}
		run, rev, err := s.load(ctx, runID)
		if err != nil {
			return 0, err
		}
		i := taskIndex(run, taskID)
		if i < 0 || TaskCommandDigest(run.Tasks[i]) != wait.digest {
			return 0, model.ErrConflict
		}
		if !standaloneManualRun(run) || run.Pause != nil || run.CommandFence != "" {
			return rev, nil
		}
		settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
		if err != nil {
			return 0, err
		}
		run.RefreshManualBuildSettings(settings.Value)
		limits, cap := marshal.EffectiveWorkerLimits(run.Settings)
		provider := wait.Admission.Provider
		if provider != "" {
			cap = workerProviderLimit(limits, provider)
		}
		held := 0
		for _, task := range run.Tasks {
			if holdsWorkerSlot(task, run.Tasks[i]) && (provider == "" || normalizeProvider(task.Worker) == provider) {
				held++
			}
		}
		if held < cap {
			return rev, nil
		}
	}
}

// warnManualHost tells the owner that work they ordered in Manual starts on a
// machine that is hot, busy or low on memory: why, what was measured and one
// suggestion. It is one line, through note or else in Activity, and it never
// holds or lowers anything.
func (s *MarshalService) warnManualHost(run marshal.Run, what string, note func(string)) {
	if note == nil {
		note = s.RecordActivity
	}
	if note == nil || s.runtime == nil || run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return
	}
	if line := manualHostWarning(s.runtime.pollingService.Load().HostGuard(), what); line != "" {
		note(line)
	}
}

// manualHostWarning names every active reason with its reading and gives the
// suggestion of the most urgent one. It is empty when nothing is wrong.
func manualHostWarning(guard HostGuardState, what string) string {
	if len(guard.Warnings) == 0 {
		return ""
	}
	var reasons []string
	for _, w := range guard.Warnings {
		reasons = append(reasons, w.Reason+": "+w.Reading)
	}
	return fmt.Sprintf("%s. The %s starts as you ordered. %s.", strings.Join(reasons, ". "), what, guard.Warnings[0].Suggestion)
}

// ManualRunStage runs one owner-selected operation against the advertised run
// revision. Build includes collecting the worker's output as its result.
func (r *Runtime) ManualRunStage(ctx context.Context, s *MarshalService, runID string, revision int64, stage, taskID string) (string, error) {
	fromScratch := stage == "build.from-scratch"
	if fromScratch {
		stage = "build"
	}
	if manualBuildStageName(stage) {
		ctx = context.WithValue(ctx, manualRebuildKey{}, manualRebuildOrder{fromScratch: fromScratch})
	}
	queue := marshal.ManualSafeguardsOptional && manualBuildStageName(stage) && IsMarshalChatOrder(ctx)
	binding, _ := ctx.Value(manualBuildQueueKey{}).(manualBuildQueue)
	if queue {
		ctx = onceManualBuildNotes(ctx)
	}
	var pending *manualBuildCapacityWait
	for {
		reply, err := r.manualRunStage(ctx, s, runID, revision, stage, taskID, queue, binding, pending)
		wait, ok := err.(*manualBuildCapacityWait)
		if !ok {
			return reply, err
		}
		if wait != pending {
			binding.notify(wait.Error())
		}
		pending = wait
		revision, err = s.waitManualBuildCapacity(ctx, runID, taskID, wait)
		if err != nil {
			return "", err
		}
		binding.digest = wait.digest
	}
}

func (r *Runtime) manualRunStage(ctx context.Context, s *MarshalService, runID string, revision int64, stage, taskID string, queue bool, binding manualBuildQueue, pending *manualBuildCapacityWait) (reply string, retErr error) {
	requireOwner := r.requireManualPlanningOwner
	if stage == "drop" && marshal.ManualSafeguardsOptional {
		requireOwner = r.requireLocalLifecycleOwner
	}
	actor, err := waitedStepActor, error(nil)
	if !r.isWaitedStep(ctx, runID, stage, taskID) {
		actor, err = requireOwner(ctx)
	}
	if err != nil {
		return "", err
	}
	if s.runtime != r {
		return "", model.ErrUnauthorized
	}
	if stage == "merge" {
		if err := CheckMarshalChatMergeOrder(ctx, runID, taskID); err != nil {
			return "", err
		}
	}
	writer := s.runWriter(runID)
	if stage != "drop" && stage != "review" {
		if err := writer.reviewBlocker(taskID); err != nil {
			return "", err
		}
	}
	seen, _ := ctx.Value(manualTaskTargetKey{}).(string)
	if stage == "review" {
		if provider := ManualReviewProvider(ctx); provider != "" && !slices.Contains(handInReviewProviders, provider) {
			return "", errors.New("unknown review provider")
		}
		seen = ManualReviewTarget(ctx)
	}
	if marshal.ManualSafeguardsOptional || stage == "review" {
		current, currentRev, readErr := s.readRun(ctx, runID)
		queue = queue && readErr == nil && standaloneManualRun(current)
		if queue && binding.digest != "" {
			// The wait for a free worker slot keeps this one current.
			seen = binding.digest
		}
		if i := taskIndex(current, taskID); seen == "" && readErr == nil && currentRev == revision && i >= 0 {
			seen = TaskCommandDigest(current.Tasks[i])
		}
	}
	var attempt marshal.ManualAttempt
	var attemptOutcome string
	reviewLocked := false
	if stage == "review" {
		// A saved Board command hands off its queue entry to the review attempt.
		if err := startDeferredBoardCommand(ctx); err != nil {
			return "", err
		}
		var finish func() error
		ctx, attempt, finish, err = r.startManualAttempt(ctx, runID, taskID, stage, time.Time{})
		if err != nil {
			return "", err
		}
		defer func() {
			if reviewLocked {
				defer writer.mu.Unlock()
			}
			retErr = r.finishManualAttempt(ctx, s, attempt, finish(), retErr, attemptOutcome)
		}()
		if err := waitManualPlanWriter(ctx, &writer.mu); err != nil {
			return "", err
		}
		reviewLocked = true
	} else if marshal.ManualSafeguardsOptional {
		// The owner can save orders while a review or merge is in progress.
		// A build leaves the run free while its worker works.
		directBuild, _ := ctx.Value(manualBuildOrderKey{}).(bool)
		if DeferredOwnerApply(ctx) {
			if err := lockManualOwnerOrder(ctx, writer); err != nil {
				return "", err
			}
		} else if queue && directBuild && pending == nil {
			if err := lockManualOwnerOrder(ctx, writer); err != nil {
				return "", err
			}
		} else if queue {
			if !writer.mu.TryLock() {
				if writer.longStepNow() != "" {
					binding.notify("another step on this run is finishing")
				}
				if err := waitManualPlanWriter(ctx, &writer.mu); err != nil {
					return "", err
				}
			}
		} else if err := lockManualRun(ctx, writer, manualBuildStageName(stage)); err != nil {
			return "", err
		}
	} else {
		if err := waitManualPlanWriter(ctx, &writer.mu); err != nil {
			return "", err
		}
	}
	if stage != "review" {
		defer writer.mu.Unlock()
		defer func() {
			retErr = s.settleLimitAsk(context.WithoutCancel(ctx), runID, taskID, stage, retErr)
		}()
	} else {
		defer func() {
			if retErr == nil {
				return
			}
			var blocked *reviewStartError
			if !errors.As(retErr, &blocked) {
				reason := reviewCouldNotRun + reviewErrorText(retErr)
				if cause := context.Cause(ctx); errors.Is(cause, ErrMarshalClosing) {
					reason = reviewClosedReason
				} else if cause != nil {
					reason = reviewErrorText(cause)
				}
				blocked = reviewUnavailable("", reason, time.Time{}, retErr)
				// A reviewer's raw error can carry a secret or format
				// characters: it leaves the stage redacted, as the attempt
				// outcome is.
				retErr = &providerError{text: reviewErrorText(retErr), cause: retErr}
			}
			wait, saveErr := s.recordRequestedReviewWait(context.WithoutCancel(ctx), runID, taskID, seen, blocked.wait)
			attemptOutcome = wait.Description()
			if saveErr != nil {
				retErr = errors.Join(retErr, fmt.Errorf("could not record the review outcome: %w", saveErr))
				return
			}
			if blocked.limit && !wait.Superseded && ctx.Err() == nil {
				if err := s.recordReviewLimitAsk(context.WithoutCancel(ctx), runID, taskID, blocked); err != nil {
					retErr = errors.Join(retErr, fmt.Errorf("could not save the question about the limit: %w", err))
					return
				}
			}
			if wait.Superseded || (blocked.wait.Provider != "" && ctx.Err() == nil) {
				reply = taskID + " " + attemptOutcome + "."
				retErr = nil
			}
		}()
		if err := s.waitReviewSlot(ctx, writer, runID, attempt); err != nil {
			return "", err
		}
	}
	if stage != "drop" && stage != "review" {
		if err := writer.reviewBlocker(taskID); err != nil {
			return "", err
		}
	}
	if marshal.ManualSafeguardsOptional && stage != "review" {
		defer writer.setLongStep("")
		if !manualBuildStageName(stage) {
			writer.setLongStep(stage)
		}
	}
	if !manualBuildStageName(stage) {
		// A review, merge, check or the like has begun once it holds the
		// writer. A build has not: it waits for worker admission and capacity
		// first and signals when its worker is launched (buildManualHandIn).
		noteDeferredOwnerStarted(ctx)
	}
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return "", err
	}
	sequence, sequenced := ctx.Value(ownerSequenceTaskKey{}).(OwnerSequenceTask)
	reviewed := false // another review accepted this hand-in while the order waited
	if sequenced {
		i := taskIndex(run, taskID)
		if err := ctx.Err(); err != nil {
			return "", err
		}
		reviewed = i >= 0 && stage == "review" && s.reviewedMeanwhile(ctx, runID, run.Tasks[i], sequence.Digest, sequence)
		if i < 0 || !reviewed && !sequence.Matches(run, run.Tasks[i], stage) {
			return "", fmt.Errorf("%w: the saved order's plan or task changed", model.ErrConflict)
		}
		if stage == "merge" && !sequence.DirectMerge {
			_, accepted, err := r.OwnerSequenceReview(ctx, runID, taskID, sequence)
			if err != nil {
				return "", err
			}
			if !accepted {
				return "", errors.New("the saved hand-in has no accepting review")
			}
		}
	}
	taskBound := stage == "review" || standaloneManualRun(run) ||
		stage == "drop" && marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto
	if !sequenced && (rev != revision || seen != "" && taskBound) {
		// Tasks of one run move at the same time, so the run's revision
		// changes while the owner orders a step on another task. The order
		// is then bound to its own task: it stands when that task is still
		// exactly as the owner saw it. Every save stays compare-and-swap.
		i := taskIndex(run, taskID)
		reviewed = i >= 0 && stage == "review" && s.reviewedMeanwhile(ctx, runID, run.Tasks[i], seen, OwnerSequenceTask{Reviewer: ManualReviewProvider(ctx)})
		if seen == "" || !taskBound {
			return "", model.ErrConflict
		}
		if i < 0 || !reviewed && !manualTaskStands(stage, run.Tasks[i], seen) {
			return "", &manualTaskChangedError{taskID}
		}
	}
	if stage == "drop" && marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto {
		if err := unfinishedMarshalOperation(run); err != nil {
			return "", err
		}
		if run.State == marshal.Closed {
			return "", errors.New("the run is closed")
		}
		if err := startDeferredBoardCommand(ctx); err != nil {
			return "", err
		}
		return s.dropOwnerTask(ctx, runID, run, rev, taskID, actor, IsMarshalChatOrder(ctx))
	}
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return "", ErrManualStageRequiresOwner
	}
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return "", err
	}
	goal, err := r.ManualGoal(ctx)
	if standaloneManualRun(run) && (err != nil || !p.Goal.Matches(goal)) {
		// Older default-edition orders can outlive the goal that opened them.
		goal, err = r.manualRunGoal(ctx, p)
	}
	if err != nil {
		return "", err
	}
	if !p.Goal.Matches(goal) {
		return "", model.ErrGoalConflict
	}
	if reply, closed := s.manualClosedRunReply(ctx, runID, run, stage); closed {
		return reply, nil
	}
	if stage != "review" {
		if err := startDeferredBoardCommand(ctx); err != nil {
			return "", err
		}
	}
	if stage == "review" && run.State == marshal.Closed {
		return "", errors.New("the run is closed")
	}
	if stage == "check" || stage == "close" {
		taskID = ""
	}
	recordingRetry := manualBuildStageName(stage) && manualHandInRetryTask(run, taskID)
	unread := "" // says that a recorded hand-in could not be read back
	startAttempt := func() (func(), error) {
		var finish func() error
		var err error
		phase := manualAttemptStage(stage)
		started := time.Now()
		deadline := started.Add(marshalRoleTurnTimeout())
		if phase == "build" && !recordingRetry {
			if standaloneManualRun(run) {
				deadline = started.Add(manualBuildLimitFor(run.Settings))
			} else {
				deadline = started.Add(s.manualBuildLimit(ctx))
			}
			wall := &manualBuildWall{}
			if taskIndex(run, taskID) >= 0 && (stage == "build" || marshal.ManualSafeguardsOptional) {
				wall.started = started
			}
			ctx = context.WithValue(ctx, manualBuildWallKey{}, wall)
		}
		ctx, attempt, finish, err = r.startManualAttempt(ctx, runID, taskID, phase, deadline)
		if err != nil {
			return nil, err
		}
		return func() {
			if _, waiting := retErr.(*manualBuildCapacityWait); waiting {
				if err := r.finishManualAttempt(ctx, s, attempt, finish(), nil, "waiting for worker capacity"); err != nil {
					retErr = err
				}
				return
			}
			retErr = r.finishManualAttempt(ctx, s, attempt, finish(), retErr, attemptOutcome)
			if unread != "" && retErr != nil && !IsManualAttemptStopped(retErr) {
				retErr = fmt.Errorf("%s\n%w", unread, retErr)
			}
		}, nil
	}
	if stage == "merge" && run.State == marshal.Verifying && standaloneManualRun(run) && !sequenced {
		if i := taskIndex(run, taskID); i >= 0 && run.Tasks[i].State == marshal.Merged {
			// The task is merged but its delivery stopped: merging it again
			// retries the delivery, whichever order the Board shows now.
			finish, err := startAttempt()
			if err != nil {
				return "", err
			}
			defer finish()
			reply, err := s.deliverMergedManual(ctx, runID, taskID, actor, "is delivered")
			if err != nil {
				attemptOutcome = deliveryStopOutcome(err)
			}
			var stop *DeliveryStopError
			if err != nil && !errors.As(err, &stop) {
				return "", err
			}
			return reply, nil
		}
	}
	if i := taskIndex(run, taskID); i >= 0 && manualBuildStageName(stage) {
		// Before the attempt is recorded and before its folder is touched.
		if err := s.OwnerConversationOn(runID, run.Tasks[i]); err != nil {
			return "", err
		}
	}
	if freed, err := s.freeStrandedManualBuild(ctx, runID, run, taskID); err != nil {
		return "", err
	} else if freed {
		if run, rev, err = s.load(ctx, runID); err != nil {
			return "", err
		}
	}
	if err := unfinishedMarshalOperation(run); err != nil {
		return "", err
	}
	recoverReviewPause := stage == "accept-unreviewed" && marshal.ManualSafeguardsOptional && (run.State == marshal.AwaitingUser || run.Pause != nil)
	if recoverReviewPause {
		if pausedTask := ManualReviewPauseTask(run); pausedTask == "" || pausedTask != taskID {
			return "", marshalPauseError(run)
		}
	}
	if stage == "drop" {
		if !standaloneManualRun(run) {
			return "", errors.New(DropNeedsAmendedPlan)
		}
		if err := writer.reviewBlocker(taskID); err != nil {
			return "", err
		}
		return s.dropOwnerTask(ctx, runID, run, rev, taskID, actor, IsMarshalChatOrder(ctx))
	}
	if stage == "close" && marshal.ManualSafeguardsOptional && standaloneManualRun(run) && manualNothingBuilt(run) {
		return s.closeUnbuiltManualRun(ctx, runID, run, rev, actor)
	}
	if err := s.requireUncancelledScope(ctx, runID, run, rev); err != nil {
		return "", err
	}
	var checkedMerge ManualCheckedMerge
	if i := taskIndex(run, taskID); stage == "merge" && i >= 0 {
		checkedMerge, err = ReadManualCheckedMerge(ctx, s.Store, runID, run.Tasks[i])
		if err != nil {
			return "", err
		}
	}
	if provider := ManualReviewProvider(ctx); stage == "review" && (provider != "" || sequence.Reviewer != "") {
		if sequenced && provider != sequence.Reviewer {
			return "", model.ErrConflict
		}
		i := taskIndex(run, taskID)
		if i < 0 {
			return "", manualStageReady(run, stage, taskID)
		}
		task := run.Tasks[i]
		if !sequenced {
			sequence = OwnerSequenceTask{Reviewer: provider, Attempt: MarshalReviewAttempt(task), Commit: task.ResultCommit}
		}
		prior, readErr := s.Store.GetMarshalReview(ctx, runID, taskID, sequence.Attempt)
		if readErr != nil && !errors.Is(readErr, model.ErrNotFound) {
			return "", readErr
		}
		if readErr == nil && !sequence.acceptsReviewer(prior.Value) && MarshalReviewAttempt(task) == sequence.Attempt {
			// Allocate an immutable evidence slot for a new verdict without
			// counting a return or rebuilding the owner's result.
			task = task.HandInSnapshot()
			run.Tasks[i] = task
			if err := manualStageReady(run, stage, taskID); err != nil {
				return "", err
			}
			hand, err := s.Store.GetMarshalHandIn(ctx, runID, taskID, sequence.Attempt)
			if err != nil {
				return "", err
			}
			if hand.Value.ResultCommit != sequence.Commit {
				return "", model.ErrConflict
			}
			event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalTaskHandedIn, map[string]any{"result_commit": sequence.Commit, "review_again_with": sequence.Reviewer})
			if err != nil {
				return "", err
			}
			run.Tasks[i].EvidenceAttemptBase++
			if err = s.saveCommandResult(ctx, runID, run, rev, &event, &hand.Value, sequence.Attempt+1); err != nil {
				return "", err
			}
			seen = TaskCommandDigest(run.Tasks[i])
		}
	}
	if checkedMerge.Attempt == 0 && !reviewed {
		if err := manualStageReady(run, stage, taskID); err != nil {
			return "", err
		}
	}
	if DeferredOwnerApply(ctx) && manualBuildStageName(stage) {
		if i := taskIndex(run, taskID); i >= 0 && run.Tasks[i].State == marshal.Escalated {
			return "", fmt.Errorf("task %s is escalated and needs a fresh owner decision before retrying", taskID)
		}
	}
	if standaloneManualRun(run) && manualBuildStageName(stage) &&
		(run.State == marshal.Drafting || run.State == marshal.Approved || run.State == marshal.Dispatching || run.State == marshal.Reviewing || run.State == marshal.Merging ||
			run.State == marshal.AwaitingUser && run.Pause != nil && run.Pause.Code == marshal.CodeGitIdentity) {
		rev, err = s.refreshManualBuildSettings(ctx, runID, &run, rev)
		if err != nil {
			return "", err
		}
	}
	if stage != "review" && manualAttemptStage(stage) != "" {
		finish, err := startAttempt()
		if err != nil {
			return "", err
		}
		defer finish()
	}
	if standaloneManualRun(run) {
		ctx = withStandaloneManualTurn(ctx)
	}
	switch stage {
	case "build", "build.skip-tests":
		skip := stage == "build.skip-tests"
		if skip && !marshal.ManualSafeguardsOptional {
			return "", errors.New("task checks are required in this edition")
		}
		if standaloneManualRun(run) && run.State == marshal.Drafting && p.RequiredProjectContract == nil {
			if taskIndex(run, taskID) < 0 {
				return "", fmt.Errorf("there is no task %q in this run", taskID)
			}
			// The explicit build order authorizes dispatch from this draft.
			if err := s.approveManualDraft(ctx, runID, actor); err != nil {
				return "", err
			}
		}
		rebuildBy := ""
		if i := taskIndex(run, taskID); marshal.ManualSafeguardsOptional && i >= 0 && run.Tasks[i].State == marshal.HandedIn {
			rebuildBy = actor
		}
		ctx = context.WithValue(ctx, manualSkipChecksKey{}, skip)
		ctx = onceManualBuildNotes(ctx)
		// A hot or busy machine never holds this build: the owner is told once,
		// when its worker has started. A governed build can end with asking for
		// an approval, so there only the execution knows that a worker starts.
		note := manualBuildHooksOf(ctx).note
		warnHost := sync.OnceFunc(func() { s.warnManualHost(run, "build of "+taskID, note) })
		if i := taskIndex(run, taskID); i >= 0 && run.Tasks[i].Mode == marshal.Governed {
			ctx = execution.WithWorkerStart(ctx, warnHost)
		} else {
			ctx = WithManualBuildHooks(ctx, warnHost, nil)
		}
		var h marshal.HandIn
		if recordingRetry {
			if order, _ := ctx.Value(manualRebuildKey{}).(manualRebuildOrder); order.fromScratch {
				return "", errors.New("finish recording the retained hand-in before building from scratch")
			}
			// Recording a kept hand-in again launches no worker.
			noteDeferredOwnerStarted(ctx)
			writer.setLongStep(manualHandInStep)
			h, err = s.retryManualHandIn(ctx, runID, run, taskID)
		} else {
			for {
				h, err = s.buildManualHandIn(ctx, writer, &run, runID, taskID, rebuildBy, attempt)
				if err != nil || h.ResultCommit != "" {
					break
				}
				current, _, readErr := s.load(ctx, runID)
				if readErr != nil {
					err = readErr
					break
				}
				i := taskIndex(current, taskID)
				if i < 0 || current.Tasks[i].InterruptedRetry == 0 || current.Pause != nil {
					break
				}
				ctx = context.WithValue(ctx, manualRebuildKey{}, manualRebuildOrder{})
				run, rebuildBy = current, ""
			}
		}
		if err != nil {
			var admission *DispatchAdmissionError
			if queue && standaloneManualRun(run) && !recordingRetry && errors.As(err, &admission) && admission.Admission.Code == AdmissionCapacity {
				current, _, readErr := s.load(ctx, runID)
				if i := taskIndex(current, taskID); readErr == nil && i >= 0 {
					// Admission never launched a worker. End this attempt without
					// charging the wait or using up the next attempt's deadline.
					manualBuildWallOf(ctx).started = time.Time{}
					return "", &manualBuildCapacityWait{admission, TaskCommandDigest(current.Tasks[i])}
				}
			}
			return "", err
		}
		// The hand-in is recorded: a deadline that passes during Marshal's
		// own follow-up does not discard it or call the build timed out.
		ctx = driver.DetachDeadline(ctx)
		markManualHandInKept(ctx)
		after, snapshotErr := s.Snapshot(ctx, runID)
		i := taskIndex(after, taskID)
		returned := snapshotErr == nil && i >= 0 && after.Tasks[i].State != marshal.HandedIn
		noChanges := h.ResultCommit == "" || h.Unchanged()
		standalone := standaloneManualRun(run)
		if reason := s.denialReason(ctx, taskID, h, run.Settings); reason != "" {
			return "", &ManualBuildFailure{TaskID: taskID, Reason: reason, Recorded: returned}
		}
		if noChanges && (h.ResultCommit == "" || returned) && !standalone {
			if reason := failedBuildCheck(h); reason != "" {
				return "", &ManualBuildFailure{TaskID: taskID, Reason: reason}
			}
			return "", fmt.Errorf("the worker stopped without changes to %s%s", taskID, manualNoChangeBuildDetails(h))
		}
		// A standalone build that failed is reported in one line; a hand-in
		// with work that was sent back adds why in full and where the
		// worker's commit is kept (below).
		var failure *ManualBuildFailure
		if standalone && (h.ResultCommit == "" || returned) {
			var decision events.Event
			if returned {
				decision = s.manualReturnDecision(ctx, runID, taskID)
			}
			reason, _ := decision.Data[ManualBuildFailureKey].(string)
			if reason != "" && decision.Data["manual_request_id"] == attempt.RequestID {
				failure = &ManualBuildFailure{TaskID: taskID, Reason: reason, Recorded: true}
			} else {
				fallback := "the hand-in was not kept"
				if noChanges {
					fallback = firstNonEmpty(strings.TrimPrefix(workerScopeBlocker(h), ". The worker said: "), "the worker stopped without changes")
				} else if reason, _ := decision.Data["reason"].(string); reason != "" {
					fallback, _, _ = strings.Cut(reason, "; ")
				}
				failure = &ManualBuildFailure{TaskID: taskID, Reason: manualBuildFailureReason(h, fallback)}
			}
			if noChanges || !returned || i < 0 {
				return "", failure
			}
		}
		if i >= 0 {
			h.PermissionDenials = marshal.AffectingDenials(after.Tasks[i], h)
		}
		details := manualWorkerBuildDetails(h)
		if returned {
			// Say why it was sent back: a bare "was not kept" left the
			// owner rebuilding into the same return.
			worktree := filepath.Join(s.Worktrees, taskArtifactID(runID, after.Tasks[i]))
			location := "worktree " + worktree
			reason := s.manualReturnReason(ctx, runID, taskID)
			if marshal.ManualSafeguardsOptional {
				location = s.manualWorktreeLocation(worktree, taskID)
				reason = strings.ReplaceAll(reason, worktree, location)
				details = strings.ReplaceAll(details, worktree, location)
			}
			why := ""
			if reason != "" {
				why = ": " + manualBuildText(reason, 2000)
			}
			kept := ""
			if h.ResultCommit != "" {
				kept = fmt.Sprintf(". The worker's work is kept: commit %s on branch %s (%s)", shortCommit(h.ResultCommit), after.Tasks[i].Branch, location)
			}
			fix := ""
			if strings.Contains(why, "out of scope file") {
				fix = fmt.Sprintf(". To allow those files, widen the task (/marshal files %s <file>..., or ask the Marshal), then build it again", taskID)
			}
			detail := fmt.Sprintf("the hand-in of %s was not kept (task is %s)%s%s%s%s; rebuild it with /marshal build %s", taskID, after.Tasks[i].State, why, details, kept, fix, taskID)
			if failure != nil {
				failure.Reason += "\n" + strings.ToUpper(detail[:1]) + detail[1:]
				return "", failure
			}
			return "", errors.New(detail)
		}
		if i < 0 {
			// The hand-in is recorded, but what it led to is not known: say
			// that, and offer neither a merge nor another build.
			why := "the task is missing from it"
			if snapshotErr != nil {
				why = manualBuildText(snapshotErr.Error(), 200)
			}
			unread = fmt.Sprintf("Build finished: the work on %s is kept as commit %s, but Marshal could not read the run (%s), so its result is not known. See /marshal status before you build it again.", taskID, shortCommit(h.ResultCommit), why)
			return unread, nil
		}
		next := fmt.Sprintf("Next: review it (%s).", manualNext("review", taskID))
		if marshal.ManualSafeguardsOptional {
			next = fmt.Sprintf("Next: %s (%s). A review first is optional (%s).", manualMergeEffect(run, taskID), manualNext("merge", taskID), manualNext("review", taskID))
		}
		if line := after.Tasks[i].DoesNotCompile(); line != "" {
			return fmt.Sprintf("Build finished: %s. It is not offered for merge: %s.", line, marshal.DoesNotCompileAction(taskID)), nil
		}
		if note := after.Tasks[i].BuildNoteLine(); note != "" {
			details += "; " + note
		}
		if failed := after.Tasks[i].CheckFailedLine(); failed != "" {
			// A failed check is never offered for merge. A hand-in without
			// changes also says why the worker stopped, as a refused build
			// does: the check failing is only the consequence.
			if noChanges {
				if reason := noChangeCheckReason(h); reason != "" {
					failed += reason + "."
				}
			}
			return "Build finished: " + failed, nil
		}
		if line := after.Tasks[i].CheckNotRunLine(); line != "" {
			return "Build finished: " + line, nil
		}
		if line := after.Tasks[i].CheckLine(); line != "" {
			details += " · " + line
		}
		if h.Unchanged() {
			return fmt.Sprintf("Build finished: %s handed in without changes%s. %s", taskID, details, next), nil
		}
		if after.Tasks[i].EffectiveType() != marshal.TaskChange {
			return fmt.Sprintf("Build finished: %s handed in%s. %s", taskID, details, next), nil
		}
		return fmt.Sprintf("Build finished: %s changed %s%s. %s", taskID, manualBuildText(strings.Join(h.FilesTouched, ", "), 600), details, next), nil
	case "review":
		task := run.Tasks[taskIndex(run, taskID)]
		handInAttempt := MarshalReviewAttempt(task)
		advisory := marshal.ManualSafeguardsOptional
		if advisory && !task.PlanCheckRecheck {
			_, err := s.Store.GetMarshalHandIn(ctx, runID, taskID, handInAttempt)
			if err != nil {
				return "", err
			}
			if row, err := s.Store.GetMarshalReview(ctx, runID, taskID, handInAttempt); err == nil && s.isPrimaryReview(row.Value) && sequence.acceptsReviewer(row.Value) {
				attemptOutcome = "already reviewed"
				if err := s.clearReviewWait(ctx, runID, run, task); err != nil {
					return "", err
				}
				reasons := s.manualReviewReplyReasons(ctx, runID, taskID, handInAttempt, row.Value)
				return "This hand-in was already reviewed; no new review ran. " + manualReviewReply(taskID, row.Value.Verdict, task.State, reasons), nil
			} else if err != nil && !errors.Is(err, model.ErrNotFound) {
				return "", err
			}
		}
		var advice marshal.Review
		cancel := context.CancelFunc(func() {})
		defer func() { cancel() }()
		reviewCtx := ctx
		var reviewTurn func() (context.Context, error)
		reviewTurn = func() (context.Context, error) {
			deadline := time.Now().Add(marshalRoleTurnTimeout())
			if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
				deadline = d
			}
			if err := s.Store.StartManualReviewTurn(ctx, s.ProjectID, attempt.RequestID, deadline); err != nil {
				return nil, err
			}
			attempt.Deadline = deadline
			cancel()
			reviewCtx, cancel = context.WithDeadline(ctx, deadline)
			reviewCtx = context.WithValue(reviewCtx, reviewWriterContextKey{}, writer)
			reviewCtx = context.WithValue(reviewCtx, requestedReviewKey{}, true)
			reviewCtx = context.WithValue(reviewCtx, reviewAgainKey{}, reviewTurn)
			if advisory {
				reviewCtx = withAdvisoryReview(reviewCtx, &advice)
			}
			return reviewCtx, nil
		}
		if _, err := reviewTurn(); err != nil {
			return "", err
		}
		s.warnManualHost(run, "review of "+taskID, manualBuildHooksOf(ctx).note)
		verdict, err := s.Review(reviewCtx, runID, taskID, unknownMarshalCharge())
		if err != nil {
			return "", errors.Join(err, reviewCtx.Err())
		}
		if verdict == "" {
			return "", model.ErrConflict
		}
		if provider := ManualReviewProvider(ctx); provider != "" {
			defer func() {
				if retErr == nil && reply != "" {
					reply = reviewProviderConfirmation(provider) + reply
				}
			}()
		}
		if err := s.clearReviewWait(context.WithoutCancel(ctx), runID, run, task); err != nil {
			return "", err
		}
		var reasons []string
		if advice.Reviewer != "" {
			reasons = s.manualReviewReplyReasons(ctx, runID, taskID, handInAttempt, advice)
		} else if review, err := s.Store.GetMarshalReview(ctx, runID, taskID, handInAttempt); err == nil {
			reasons = s.manualReviewReplyReasons(ctx, runID, taskID, handInAttempt, review.Value)
		}
		state := marshal.TaskState("")
		mergeWarning := ""
		if after, err := s.Snapshot(ctx, runID); err == nil {
			if pause := after.Pause; pause != nil && pause.Code == marshal.CodePlanCheckFix && pause.TaskID == taskID {
				attemptOutcome = "plan check fix requested"
				return pause.DisplayReason(), nil
			}
			if i := taskIndex(after, taskID); i >= 0 {
				state = after.Tasks[i].State
				if supplier := after.Tasks[i].WaitForTask; supplier != "" && state == marshal.Returned {
					attemptOutcome = "review returned for a dependency"
					if j := taskIndex(after, supplier); j >= 0 && after.Tasks[j].State == marshal.Merged {
						return fmt.Sprintf("Rebuild %s on the merged change from %s (%s). This return did not use rework allowance.", taskID, supplier, manualNext("build", taskID)), nil
					}
					return fmt.Sprintf("%s waits for %s to merge before rebuilding. This return did not use rework allowance.", taskID, supplier), nil
				}
				option, err := ReadManualCheckedMerge(ctx, s.Store, runID, after.Tasks[i])
				if err != nil {
					return "", err
				}
				mergeWarning = option.Warning
			}
		}
		attemptOutcome = ManualReviewOutcome(verdict, state)
		if mergeWarning != "" && (state == marshal.Returned || state == marshal.Reassigned || state == marshal.Escalated) {
			check := "Your check passed."
			if s, err := s.Snapshot(ctx, runID); err == nil {
				if i := taskIndex(s, taskID); i >= 0 && s.Tasks[i].CheckCouldNotRun() {
					check = "Your check was not run: " + strings.TrimSuffix(s.Tasks[i].OwnerCheckLine, ".") + "."
				}
			}
			return mergeWarning + "\n" + check + " You can merge this hand-in with /marshal merge " + taskID + ".", nil
		}
		return manualReviewReply(taskID, verdict, state, reasons), nil
	case "accept-unreviewed":
		if !marshal.ManualSafeguardsOptional {
			return "", errors.New("task review is required in this edition")
		}
		i := taskIndex(run, taskID)
		if i < 0 || run.Tasks[i].State != marshal.HandedIn {
			return "", errors.New("task has no hand-in")
		}
		task := &run.Tasks[i]
		if err := marshal.SetTaskState(task, marshal.Accepted); err != nil {
			return "", err
		}
		if recoverReviewPause {
			run.State, run.Pause = run.Pause.ResumeState, nil
		}
		data := map[string]any{"actor": actor, "review_omitted": true, "result_commit": task.ResultCommit}
		s.acceptedHandInChecks(ctx, runID, run, *task, data)
		if IsMarshalChatOrder(ctx) {
			data["via"] = MarshalChatOrderVia
		}
		event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalTaskAccepted, data)
		if err != nil {
			return "", err
		}
		if err := s.saveMarshalState(ctx, runID, run, rev, &event, nil, 0); err != nil {
			return "", err
		}
		merge := "merge it"
		if marshal.ManualSafeguardsOptional {
			merge = manualMergeEffect(run, taskID)
		}
		return fmt.Sprintf("%s is accepted without review. Next: %s (%s).", taskID, merge, manualNext("merge", taskID)), nil
	case "merge":
		if warning := checkedMerge.Warning; warning != "" {
			defer func() {
				if retErr != nil {
					retErr = fmt.Errorf("%s\n%w", warning, retErr)
				} else {
					reply = warning + "\n" + reply
				}
			}()
		}
		var acceptance *events.Event
		if i := taskIndex(run, taskID); i >= 0 && run.Tasks[i].State == marshal.HandedIn && marshal.ManualSafeguardsOptional {
			// The owner's merge order is the acceptance: it is recorded as an
			// acceptance without review, as accept-unreviewed records it, once
			// nothing refuses the merge.
			task := &run.Tasks[i]
			data := map[string]any{"actor": actor, "review_omitted": true, "result_commit": task.ResultCommit, "accepted_by": ManualMergeAcceptance}
			if stored, err := s.Store.GetMarshalReview(ctx, runID, taskID, 1+task.EvidenceAttemptBase+taskReturns(*task)); err == nil && s.isPrimaryReview(stored.Value) {
				data["review_omitted"], data["review_advised"] = false, true
			}
			s.acceptedHandInChecks(ctx, runID, run, *task, data)
			if IsMarshalChatOrder(ctx) {
				data["via"] = MarshalChatOrderVia
			}
			event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalTaskAccepted, data)
			if err != nil {
				return "", err
			}
			acceptance = &event
		}
		if err := s.merge(ctx, runID, taskID, checkedMerge, actor, acceptance); err != nil {
			var refused *MergeRefusedError
			if errors.As(err, &refused) {
				// Nothing changed: the hand-in is still a finished hand-in.
				// The first line holds the whole reason with the check's
				// output, so the Activity line has it too.
				why := manualOneLine(plainMergeRefusal(refused.Reason))
				attemptOutcome = "not merged: " + why
				if fn, _ := ctx.Value(mergeRefusalHookKey{}).(func(string, marshal.Task)); fn != nil {
					fn(refused.OneLine(), run.Tasks[taskIndex(run, taskID)])
				}
				retry := "merge it again"
				if marshal.ManualSafeguardsOptional {
					retry = manualMergeEffect(run, taskID)
				}
				return fmt.Sprintf("%s was not merged: %s.\nIts hand-in is kept as it is; nothing was sent back for rework. Fix the cause, or change the task's check (/marshal edit %s check <command>), then %s (%s).", taskID, why, taskID, retry, manualNext("merge", taskID)), nil
			}
			return "", err
		}
		after, err := s.Snapshot(ctx, runID)
		if err != nil {
			return "", fmt.Errorf("could not confirm integration of %s: %w", taskID, err)
		}
		i := taskIndex(after, taskID)
		if i < 0 {
			return "", fmt.Errorf("could not confirm integration of %s: the task is missing from the run", taskID)
		}
		if after.Tasks[i].State != marshal.Merged {
			decision := s.manualReturnDecision(ctx, runID, taskID)
			if line := MergeRefusalNotice(decision); line != "" {
				attemptOutcome = line
				return line, nil
			}
			return "", fmt.Errorf("could not confirm the merge of %s: the task is now %s", taskID, after.Tasks[i].State)
		}
		alreadyPresent, err := s.manualIntegrationReusedHead(ctx, runID, taskID)
		if err != nil {
			return "", fmt.Errorf("could not confirm the integration commit for %s: %w", taskID, err)
		}
		integrated := taskID + " is merged."
		if alreadyPresent {
			integrated = taskID + " was already in the integration history. No integration commit was needed."
			attemptOutcome = "already in the integration history"
		}
		if after.State == marshal.Verifying && standaloneManualRun(after) && !sequenced {
			// A default-edition merge lands on the owner's branch: the run is
			// delivered at once, with no separate close the owner must give.
			reply, err := s.deliverMergedManual(ctx, runID, taskID, actor, "is merged and delivered")
			if err != nil {
				attemptOutcome = deliveryStopOutcome(err)
			}
			if alreadyPresent {
				if err == nil {
					if strings.HasPrefix(reply, ManualDeliveryNoFinalCheck) {
						reply = integrated + " " + reply
					} else {
						reply = integrated + strings.Replace(reply, taskID+" is merged and delivered:", " Run delivered:", 1)
					}
				} else {
					reply = integrated + strings.Replace(reply, taskID+" is merged, but putting", " Putting", 1)
				}
			}
			return reply, nil
		}
		next := ""
		if after.State == marshal.Verifying {
			next = " All remaining tasks are merged into the run branch. Deliver them to your branch with /marshal close"
			if !marshal.ManualSafeguardsOptional {
				next = " All remaining tasks are merged into the run branch. Verify the result with /marshal check"
			}
			next += "."
		}
		if next == "" && standaloneManualRun(after) && marshal.ManualSafeguardsOptional {
			next = " " + s.manualIntegratedWhere(ctx, after)
			if alreadyPresent {
				next = " It is merged into the run; " + s.manualIntegratedWhere(ctx, after)
			} else {
				integrated = taskID + " is merged into the run;"
			}
		}
		return integrated + next, nil
	case "check":
		if run.State != marshal.Verifying && (run.Pause == nil || run.Pause.ResumeState != marshal.Verifying) {
			return "", errors.New("merge all tasks before running the final check")
		}
		result, err := s.VerifyMerged(ctx, runID, unknownMarshalCharge())
		if result != verification.VerifiedComplete {
			if after, readErr := s.Snapshot(ctx, runID); readErr == nil && after.FinalCheckRefused() {
				return RedactApprovalText(after.Pause.DisplayReason() + " " + strings.Join(after.Pause.DisplayResolutions(), " ")), nil
			}
		}
		if refused := finalCheckRefusal(err); refused != nil {
			attemptOutcome = "did not accept the result"
			next := marshal.VerificationNotAcceptedNext
			if after, readErr := s.Snapshot(ctx, runID); readErr == nil && after.FinalCheckOverride() != nil {
				next = strings.Join(after.Pause.DisplayResolutions(), " ")
			}
			return refused.reason() + " " + next, nil
		}
		if err != nil {
			return "", err
		}
		if result != verification.VerifiedComplete {
			return fmt.Sprintf("Final check did not pass: %s.", firstNonEmpty(manualCheckWords[result], "the result is not complete")), nil
		}
		after, err := s.Snapshot(ctx, runID)
		if err != nil {
			return "", err
		}
		summary := "Final check passed."
		if after.FinalCheckSkipped {
			summary = finalChecksNotRunText(after)
		}
		return summary + " Next: close the run, which puts the work on your branch (" + manualNext("close", "") + ").", nil
	case "close":
		if err := s.closeManualRun(ctx, runID, actor); err != nil {
			attemptOutcome = deliveryStopOutcome(err)
			return "", err
		}
		closed, err := s.Snapshot(ctx, runID)
		if err != nil {
			return "Run delivered. Use /marshal status for the final result.", nil
		}
		return s.manualDeliveryReply(ctx, runID, closed, "Run delivered. "), nil
	default:
		return "", model.ErrInvalid
	}
}

// buildManualHandIn dispatches a worker and collects its result. The caller holds
// writer before entering and again when this function returns.
func (s *MarshalService) buildManualHandIn(ctx context.Context, writer *runWriter, run *marshal.Run, runID, taskID, rebuildBy string, attempt marshal.ManualAttempt) (marshal.HandIn, error) {
	if marshal.ManualSafeguardsOptional {
		writer.setLongStep("build setup")
	}
	d, err := s.dispatchWithBrief(ctx, runID, taskID, "", MarshalTaskBrief, rebuildBy)
	if err != nil {
		if rebuildBy != "" {
			if current, _, loadErr := s.load(context.WithoutCancel(ctx), runID); loadErr == nil && current.Operation == nil {
				switch i := taskIndex(current, taskID); {
				case i >= 0 && current.Tasks[i].State == marshal.HandedIn:
					return marshal.HandIn{}, fmt.Errorf("rebuild of %s did not start: %w\nThe earlier hand-in is intact. Next: %s (%s)", taskID, err, manualMergeEffect(current, taskID), manualNext("merge", taskID))
				case i >= 0 && (current.Tasks[i].State == marshal.Returned || current.Tasks[i].State == marshal.Reassigned):
					return marshal.HandIn{}, fmt.Errorf("rebuild of %s stopped: %w\nThe earlier hand-in commit is intact. Fix the cause, then type /marshal build %s", taskID, err, taskID)
				}
			}
			return marshal.HandIn{}, fmt.Errorf("rebuild of %s could not finish dispatching: %w\nThe earlier hand-in commit is intact. Check the rebuild with /marshal status", taskID, err)
		}
		return marshal.HandIn{}, err
	}
	if err := s.Store.SetManualAttemptPhase(ctx, s.ProjectID, attempt.RequestID, "collecting worker result"); err != nil {
		cancelErr := d.Driver.Cancel(d.Handle)
		recordErr := errors.New("Marshal could not update the Manual build's progress")
		if ctx.Err() != nil {
			return marshal.HandIn{}, errors.Join(ctx.Err(), recordErr, cancelErr)
		}
		return marshal.HandIn{}, errors.Join(recordErr, cancelErr, s.recoverManualAttempt(context.WithoutCancel(ctx), attempt))
	}
	defer func() {
		if ctx.Err() != nil {
			_ = d.Driver.Cancel(d.Handle)
		}
	}()
	// The worker is launched: only now does a saved order's build count as
	// started. A build that still waits for capacity is not started, so a stop
	// or a restart meanwhile leaves the saved order queued.
	noteDeferredOwnerStarted(ctx)
	if started := manualBuildHooksOf(ctx).started; started != nil {
		started()
	}
	s.markDispatchLive(runID, []MarshalDispatch{d})
	defer s.clearDispatchLive(runID, taskID)
	if (isExtremeBuild || standaloneManualRun(*run)) && d.Handle != nil && d.Handle.Done() != nil {
		// Only the wait for the worker happens outside the run's
		// writer: meanwhile another task of the run builds, merges, is
		// edited, reassigned or dropped. The hand-in is collected under
		// the writer again, against the run as it is then.
		writer.setLongStep("")
		writer.mu.Unlock()
		select {
		case <-d.Handle.Done():
		case <-ctx.Done():
		}
		writer.mu.Lock()
		if marshal.ManualSafeguardsOptional {
			writer.setLongStep(manualHandInStep)
		}
		if current, _, err := s.load(context.WithoutCancel(ctx), runID); err == nil {
			*run = current
		}
	} else if marshal.ManualSafeguardsOptional {
		writer.setLongStep(manualHandInStep)
	}
	return s.CollectHandIn(ctx, runID, d)
}

// Refresh only build settings, leaving the run's approved scope and other
// ceilings alone. The writer holds the run lock through worker admission.
func (s *MarshalService) refreshManualBuildSettings(ctx context.Context, id string, run *marshal.Run, rev int64) (int64, error) {
	record, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		return rev, err
	}
	if !run.RefreshManualBuildSettings(record.Value) {
		return rev, nil
	}
	if err := s.save(ctx, id, *run, rev); err != nil {
		return rev, err
	}
	return rev + 1, nil
}

// ManualReviewPauseTask names the hand-in that can recover a saved review
// pause through the owner's accept-without-review action.
func ManualReviewPauseTask(run marshal.Run) string {
	p := run.Pause
	if !marshal.ManualSafeguardsOptional || run.Settings.EffectiveWorkMode() != marshal.WorkModeManual || run.State != marshal.AwaitingUser ||
		run.Operation != nil || run.CommandFence != "" || p == nil || p.Code != marshal.CodeReviewFailed || p.Action != marshal.PauseResume || p.TaskID == "" {
		return ""
	}
	switch p.ResumeState {
	case marshal.Approved, marshal.Dispatching, marshal.Reviewing, marshal.Merging:
		if i := taskIndex(run, p.TaskID); i >= 0 && run.Tasks[i].State == marshal.HandedIn {
			return p.TaskID
		}
	}
	return ""
}

// ErrManualRunBusy reports contention for the run's writer.
var ErrManualRunBusy = errors.New("another step on this order's run is still running; its result appears in Activity")

type manualRunBusyError struct{ runID, step string }

func (e *manualRunBusyError) Error() string {
	return ManualLongStepWords(e.step) + " is still running on this run"
}
func (e *manualRunBusyError) Unwrap() error { return ErrManualRunBusy }

// ManualRunBusyStep returns the run and step seen during admission even if
// the step has already ended by the time the caller saves the order.
func ManualRunBusyStep(err error) (runID, step string) {
	var busy *manualRunBusyError
	if errors.As(err, &busy) {
		return busy.runID, busy.step
	}
	return "", ""
}

// manualRunLockWait bounds contention for short saves.
var manualRunLockWait = 2 * time.Minute

func lockManualOwnerOrder(ctx context.Context, w *runWriter) error {
	if IsOwnerSequenceTask(ctx) {
		// A step of "review X, then merge it" is about X alone: like the typed
		// command it does not wait for the reviews of other tasks. A slow step
		// holds the writer, and the stage refuses while X itself is reviewed.
		return waitManualPlanWriter(ctx, &w.mu)
	}
	if DeferredOwnerApply(ctx) {
		for {
			if err := waitManualPlanWriter(ctx, &w.mu); err != nil {
				return err
			}
			w.stateMu.Lock()
			done := w.longStepDone
			w.stateMu.Unlock()
			if done == nil {
				return nil
			}
			w.mu.Unlock()
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return lockManualRun(ctx, w, true)
}

// lockManualRun waits for short writes. An order that can be saved returns
// the running step immediately so the caller can journal it.
func lockManualRun(ctx context.Context, w *runWriter, saveIfBusy bool) error {
	started := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if w.mu.TryLock() {
			if step := w.longStepNow(); saveIfBusy && step != "" {
				w.mu.Unlock()
				return &manualRunBusyError{runID: w.runID, step: step}
			}
			return nil
		}
		waited := time.Since(started)
		if step := w.writerStep(); step != "" && (saveIfBusy || waited > 2*time.Second) {
			return &manualRunBusyError{runID: w.runID, step: step}
		}
		if waited > manualRunLockWait {
			return ErrManualRunBusy
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// manualBuildStageName reports whether stage runs a worker.
func manualBuildStageName(stage string) bool {
	return stage == "build" || stage == "build.skip-tests"
}

// ManualStopKey names the Board shortcut for Stop.
const ManualStopKey = "Ctrl+X twice"

// manualTaskBuilding refuses a step that needs a task a worker is building
// now, and names the way to stop that build.
func manualTaskBuilding(taskID, then string) error {
	return fmt.Errorf("task %s is being built by a worker now. Wait for the build to end, or use Stop (%s on the Board), then %s", taskID, ManualStopKey, then)
}

// A task save takes the run's writer between the short saves of the steps
// that run: a build holds it only while it starts and while it hands in.
func waitManualPlanWriter(ctx context.Context, mu *sync.Mutex) error {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if mu.TryLock() {
			return nil
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// ManualMergeAcceptance names, in an acceptance record, that the owner's
// merge order accepted the hand-in (default edition): no review ran.
const ManualMergeAcceptance = "owner merge order"

// AcceptedChecksKey is the key under which an acceptance record says how the
// task's checks ended on the accepted hand-in. Activity may say "checks
// passed" only for a record that carries AcceptedChecksPassed.
const (
	AcceptedChecksKey       = "worker_checks"
	AcceptedChecksPassed    = "passed"
	AcceptedChecksFailed    = "failed"
	AcceptedChecksNotRun    = "not run"
	AcceptedChecksReasonKey = "worker_checks_reason"
)

// handInChecks is how the task's checks ended on hand-in h: passed only
// when every check ran and exited zero.
func handInChecks(h marshal.HandIn) string {
	if len(h.CheckResults) == 0 {
		return AcceptedChecksNotRun
	}
	status := AcceptedChecksPassed
	start := len(h.RuntimeObserved) - len(h.CheckResults)
	for i, check := range h.CheckResults {
		if h.CheckDidNotRun(i) {
			status = AcceptedChecksNotRun
			continue
		}
		if !check.Passed {
			return AcceptedChecksFailed
		}
		if h.CheckSkipped(i) {
			status = AcceptedChecksNotRun
		}
		if start >= 0 && h.RuntimeObserved[start+i].Command == check.Command && h.RuntimeObserved[start+i].ExitCode != 0 {
			return AcceptedChecksFailed
		}
	}
	return status
}

// taskHandInChecks is handInChecks for the checks the task has now: a check
// the owner set after the build has no result in the hand-in, so it did not
// run there, whatever the earlier check did.
func taskHandInChecks(task marshal.Task, h marshal.HandIn) string {
	ended := handInChecks(h)
	// The owner's check Marshal ran on this exact result stands in for the
	// worker's result of a check the hand-in has none for.
	ownRan := func(c marshal.Check) bool {
		return c.Command == task.OwnerCheckCommand && task.OwnerCheckOutcome() != "" &&
			!slices.ContainsFunc(h.CheckResults, func(r marshal.CheckResult) bool { return r.Command == c.Command })
	}
	replaced := len(task.Checks) > 0 && !slices.ContainsFunc(task.Checks, func(c marshal.Check) bool {
		return slices.ContainsFunc(h.CheckResults, func(r marshal.CheckResult) bool { return r.Command == c.Command })
	})
	if ended != AcceptedChecksPassed && !(replaced && slices.ContainsFunc(task.Checks, ownRan)) {
		return ended
	}
	for _, c := range task.Checks {
		if ownRan(c) {
			switch task.OwnerCheckOutcome() {
			case marshal.OwnerCheckPassed:
				continue
			case marshal.OwnerCheckFailed:
				return AcceptedChecksFailed
			}
			return AcceptedChecksNotRun
		}
		if !slices.ContainsFunc(h.CheckResults, func(r marshal.CheckResult) bool { return r.Command == c.Command }) {
			return AcceptedChecksNotRun
		}
	}
	return AcceptedChecksPassed
}

// acceptedHandInChecks stamps an owner's acceptance record with how the
// checks ended on the hand-in it accepts; a hand-in that cannot be read
// proves nothing and is stamped as not run.
func (s *MarshalService) acceptedHandInChecks(ctx context.Context, runID string, run marshal.Run, task marshal.Task, data map[string]any) {
	data[AcceptedChecksKey] = AcceptedChecksNotRun
	if stored, err := s.Store.GetMarshalHandIn(ctx, runID, task.PlanTaskID, MarshalReviewAttempt(task)); err == nil {
		recordAcceptedChecks(data, run, task, stored.Value)
	}
}

// AcceptedWorkerNoteKey carries the worker's own attempt at the check as a
// secondary note; it is never the verdict.
const AcceptedWorkerNoteKey = "worker_check_note"

func recordAcceptedChecks(data map[string]any, run marshal.Run, task marshal.Task, h marshal.HandIn) {
	manual := marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
	if manual {
		for _, check := range task.Checks {
			if denial := marshal.DeniedCheck(h.PermissionDenials, check.Command); denial != "" {
				data[AcceptedWorkerNoteKey] = "the worker could not run it itself: " + marshal.WorkerDenialReason(strings.TrimPrefix(denial, "Bash: "), check.Command)
				break
			}
		}
	}
	// Marshal's own run of the check is the verdict whenever it has one.
	// In a Manual run it is the task row's own status (so a missing check or
	// one without a recorded result reads as the row reads); elsewhere only a
	// recorded outcome.
	outcome, reason := task.OwnerCheckOutcome(), task.OwnerCheckLine
	if manual {
		outcome, reason = task.CheckStatus()
	}
	if outcome != "" && outcome != marshal.OwnerCheckRunning {
		switch outcome {
		case marshal.OwnerCheckPassed:
			data[AcceptedChecksKey] = AcceptedChecksPassed
		case marshal.OwnerCheckFailed:
			data[AcceptedChecksKey] = AcceptedChecksFailed
			data[AcceptedChecksReasonKey] = reason
		default:
			data[AcceptedChecksKey] = AcceptedChecksNotRun
			data[AcceptedChecksReasonKey] = reason
		}
		return
	}
	data[AcceptedChecksKey] = taskHandInChecks(task, h)
}

// closeManualRun delivers a Manual run on the owner's close or merge order.
func (s *MarshalService) closeManualRun(ctx context.Context, runID, actor string) error {
	approved := *s
	approved.ApprovalActor = func(_ context.Context, id, purpose string) (string, error) {
		if id != runID || purpose != "close" {
			return "", model.ErrUnauthorized
		}
		return actor, nil
	}
	return approved.Close(ctx, runID)
}

// deliverMergedManual delivers a default-edition Manual run whose task is
// merged and answers for the chat: done says what happened when it worked
// ("is merged and delivered"), and a delivery that stopped says why in plain
// words, with what to do next. The task stays merged, so asking for the
// merge again tries the delivery again. The error is the stop itself, for a
// caller that tells a known stop from a failure.
func (s *MarshalService) deliverMergedManual(ctx context.Context, runID, taskID, actor, done string) (string, error) {
	err := s.closeManualRun(ctx, runID, actor)
	if err == nil {
		where := "The work is delivered."
		if after, err := s.Snapshot(ctx, runID); err == nil {
			check := ""
			if i := taskIndex(after, taskID); i >= 0 {
				check = mergeReceiptCheck(after.Tasks[i])
			}
			return s.manualDeliveryReplyChecked(ctx, runID, after, fmt.Sprintf("%s %s. ", taskID, done), check), nil
		}
		return fmt.Sprintf("%s %s. %s", taskID, done, where), nil
	}
	return manualDeliveryStopReply(taskID, err), err
}

const (
	ManualDeliveryNoFinalCheck = "Delivered."
	ManualDeliveryCheckWarning = "Delivered without a passing final check: run your own checks on the delivered commit."
	// A delivery the owner ordered past a final check that had already ended.
	manualDeliveryRefusedWarning = "Delivered although the final check did not accept the result: run your own checks on the delivered commit."
	manualDeliveryStoppedWarning = "Delivered although the final check did not finish: run your own checks on the delivered commit."
	manualFinalCheckSetup        = "No final check is set: /marshal settings to add one."
	// Said after a merge whose task check passed: the run-wide final check is
	// only an extra, named once in plain words.
	manualTaskCheckPassedAtMerge = "Your check passed again at merge."
	manualFinalCheckOptional     = "If you want one more check over the whole run, you can set it in /marshal settings."
)

// ManualDeliveryNotice describes a delivery without a passing check. Manual
// requests its optional final check per run with /marshal check. Settings
// choose the verifier policy, and the attempt history records the request.
func ManualDeliveryNotice(ctx context.Context, st *store.Store, projectID, runID string, run marshal.Run) string {
	if run.DeliveryKind != "manual_unverified" {
		return ""
	}
	if o := run.DeliveredOverCheck; o != nil {
		if o.Refused {
			return manualDeliveryRefusedWarning
		}
		return manualDeliveryStoppedWarning
	}
	if marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && st != nil && runID != "" {
		attempts, err := st.ManualAttempts(ctx, projectID, runID)
		if err == nil && !slices.ContainsFunc(attempts, func(a marshal.ManualAttempt) bool { return a.Stage == "check" }) {
			return ManualDeliveryNoFinalCheck
		}
	}
	return ManualDeliveryCheckWarning
}

// manualClosedRunNotDelivered answers a check, merge or close asked of a
// standalone Manual run the owner closed before anything was delivered.
const manualClosedRunNotDelivered = "This run was closed without delivery: your branch is unchanged."

// manualClosedRunReply explains a check, merge or close asked of a standalone
// Manual run that is already closed, from how it closed: delivered, or closed
// without delivery. It records nothing: a check attempt here would also
// change the recorded delivery notice. ok is false for any other run or stage.
func (s *MarshalService) manualClosedRunReply(ctx context.Context, runID string, run marshal.Run, stage string) (string, bool) {
	if run.State != marshal.Closed || !standaloneManualRun(run) {
		return "", false
	}
	switch stage {
	case "check", "close", "merge":
	default:
		return "", false
	}
	if run.DeliveryKind == DeliveryNotDelivered {
		if stage == "check" {
			return manualClosedRunNotDelivered + " There is no delivered commit to check, and no check was started.", true
		}
		return manualClosedRunNotDelivered + " Nothing is left to " + stage + ".", true
	}
	if stage == "check" {
		reply := "This run is already delivered. The final check cannot run after delivery. Run your checks on the delivered commit."
		if where := s.manualDeliveredWhere(ctx, run); where != manualDeliveredSomewhere {
			reply += " " + where + "."
		}
		return reply, true
	}
	// A merge already delivered this run; asking again changes nothing.
	return s.manualDeliveryReply(ctx, runID, run, "This run is already delivered. "), true
}

// ManualClosedRunCheckReply is the reply to a final check asked of the
// standalone Manual run runID once it is closed; ok is false while the run
// is open or is not a standalone Manual run. Nothing is recorded.
func (r *Runtime) ManualClosedRunCheckReply(ctx context.Context, runID string) (string, bool) {
	s := r.Marshal()
	if s == nil || runID == "" {
		return "", false
	}
	record, err := s.Store.GetMarshalRun(ctx, s.ProjectID, runID)
	if err != nil {
		return "", false
	}
	return s.manualClosedRunReply(ctx, runID, record.Value, "check")
}

func (s *MarshalService) manualDeliveryReply(ctx context.Context, runID string, run marshal.Run, prefix string) string {
	return s.manualDeliveryReplyChecked(ctx, runID, run, prefix, "")
}

// manualOverCheckText says how the final check had ended when the owner
// delivered the run anyway.
func manualOverCheckText(o marshal.FinalCheckOverride) string {
	text := " You delivered it although the final check " + o.Words() + "."
	for _, point := range o.Points {
		text += " " + RedactApprovalText(point)
	}
	if o.Refused && len(o.Points) == 0 {
		if why, ok := strings.CutPrefix(o.Reason, marshal.VerificationNotAccepted+" "); ok {
			text += " " + RedactApprovalText(why)
		}
	}
	return text + " Run your project's own checks on the delivered commit."
}

// mergeReceiptReason says why the checks of the run's last merges could not
// run, to follow "was not run"; "" when no merge recorded a reason.
func mergeReceiptReason(run marshal.Run) string {
	var lines []string
	for _, t := range run.Tasks {
		lines = append(lines, t.MergeChecksNotRun...)
	}
	if len(lines) == 0 {
		return ""
	}
	return ": " + strings.TrimSuffix(strings.Join(lines, "; "), ".")
}

func mergeReceiptCheck(task marshal.Task) string {
	if task.MergeCheckSkipped {
		return marshal.OwnerCheckNotRun
	}
	return task.OwnerCheckOutcome()
}

// manualDeliveryReplyChecked is manualDeliveryReply for a delivery that
// follows a merge. Only two verified runs earn a repeat pass.
func (s *MarshalService) manualDeliveryReplyChecked(ctx context.Context, runID string, run marshal.Run, prefix string, check string) string {
	notice := ManualDeliveryNotice(ctx, s.Store, s.ProjectID, runID, run)
	if notice == ManualDeliveryNoFinalCheck {
		// The short notice still names the branch the work is on, and says
		// so when the checkout is somewhere else now.
		if where := s.manualDeliveredWhere(ctx, run); where != manualDeliveredSomewhere {
			notice += " " + where + "."
		}
		setup := manualFinalCheckSetup
		if check == marshal.OwnerCheckNotRun {
			notice += " Your check was not run" + mergeReceiptReason(run) + "."
		} else if check == marshal.OwnerCheckPassed {
			notice += " " + manualTaskCheckPassedAtMerge
			setup = manualFinalCheckOptional
		}
		// Use a project-scoped notice ID so subsequent deliveries and
		// repeated close orders do not repeat the settings guidance.
		id := "manual-final-check-setup:" + s.ProjectID
		if admitted, _ := s.Store.AdmitNotice(ctx, "manual-delivery-reply", id, manualFinalCheckSetup, s.clock()); admitted {
			return notice + "\n" + setup
		}
		return notice
	}
	text := prefix + s.manualDeliveredWhere(ctx, run) + "."
	if run.FinalCheckSkipped {
		text += " " + finalChecksNotRunText(run)
	}
	if o := run.DeliveredOverCheck; o != nil && notice != "" {
		text += manualOverCheckText(*o)
	} else if notice == ManualDeliveryCheckWarning {
		text += " Marshal has no passing final check for this delivery. Marshal cannot run the final check after delivery: run your project's own checks on the delivered commit to verify it."
	}
	return text
}

// manualDeliveryStopReply words a delivery that stopped after the merge. A
// known stop gives its plain reason and the files in the way; Git's own
// output and the Board's "press Enter" are left out, since the chat has no
// such key.
func manualDeliveryStopReply(taskID string, err error) string {
	retry := ManualMergeAction + " (" + manualNext("merge", taskID) + ")."
	var stop *DeliveryStopError
	if !errors.As(err, &stop) {
		return fmt.Sprintf("%s is merged, but putting it on your branch stopped: %s. Once that is fixed, %s", taskID, strings.TrimSuffix(strings.TrimSpace(err.Error()), "."), retry)
	}
	reason := strings.TrimSpace(stop.Reason)
	if strings.Contains(stop.Next, "redo the order") {
		// A conflict with the branch: the plain reason and both ways on.
		return fmt.Sprintf("%s is merged, but putting it on your branch stopped: %s %s Or take back that change on your branch, then %s", taskID, reason, strings.TrimSpace(stop.Next), retry)
	}
	if stop.Cause != nil {
		if names := gitFilesInTheWay(stop.Cause.Error()); names != "" {
			return fmt.Sprintf("%s is merged, but putting it on your branch stopped: files in your checkout are in the way of the delivered ones (%s). Commit, move or remove them, then %s", taskID, names, retry)
		}
	}
	return fmt.Sprintf("%s is merged, but putting it on your branch stopped: %s. Once that is fixed, %s", taskID, strings.TrimSuffix(reason, "."), retry)
}

// deliveryStopped starts the outcome of a step whose delivery stopped for a
// reason the owner can act on; the rest is that reason and the way on.
const deliveryStopped = "not delivered: "

func deliveryStopOutcome(err error) string {
	if sentence := DeliveryStopSentence(err); sentence != "" {
		return deliveryStopped + sentence
	}
	return "failed"
}

// DeliveryStopSentence is a known delivery stop in the owner's words: what is
// in the way and what to do, without Git's own output. "" for another error.
func DeliveryStopSentence(err error) string {
	var stop *DeliveryStopError
	if !errors.As(err, &stop) {
		return ""
	}
	reason, next := stop.StopReason()
	if stop.Cause != nil {
		if names := gitFilesInTheWay(stop.Cause.Error()); names != "" {
			reason = strings.TrimSuffix(strings.TrimSpace(reason), ".") + ": files in your checkout are in the way of the delivered ones (" + names + ")."
			next = "Commit, move or remove them, then close the run again."
		}
	}
	if strings.Contains(stop.Next, "redo the order") {
		next = strings.TrimSuffix(strings.TrimSpace(next), ".") + ", or take back that change on your branch and close the run again."
	}
	return manualOneLine(redactWorkerDiagnostic(strings.TrimSpace(reason + " " + next)))
}

// ManualDeliveryStop is why the run's merged work is not on the owner's branch
// yet, from its newest finished step; "" when nothing stopped its delivery.
// attempts are newest first.
func ManualDeliveryStop(run marshal.Run, attempts []marshal.ManualAttempt) string {
	if run.State != marshal.Verifying {
		return ""
	}
	for _, a := range attempts {
		if a.Finished.IsZero() || a.Stage != "merge" && a.Stage != "close" {
			continue
		}
		reason, stopped := strings.CutPrefix(a.Outcome, deliveryStopped)
		if !stopped {
			return ""
		}
		return reason
	}
	return ""
}

// gitFilesInTheWay names the files Git listed when it refused to overwrite
// uncommitted or untracked files (the tab-indented lines of its message),
// at most maxDirtyNames of them.
func gitFilesInTheWay(output string) string {
	var names []string
	for _, line := range strings.Split(output, "\n") {
		if name, ok := strings.CutPrefix(line, "\t"); ok && strings.TrimSpace(name) != "" {
			names = append(names, strings.TrimSpace(name))
		}
	}
	if len(names) > maxDirtyNames {
		return strings.Join(names[:maxDirtyNames], ", ") + fmt.Sprintf(" and %d more", len(names)-maxDirtyNames)
	}
	return strings.Join(names, ", ")
}

// manualNext names the owner's next Manual step in plain words: the Marshal
// chat takes it as an order, the Board takes the command.
func manualNext(stage, taskID string) string {
	say, cmd := stage, "/marshal "+stage
	if taskID != "" {
		say += " " + taskID
		cmd += " " + taskID
	}
	return fmt.Sprintf("ask the Marshal to %s, or type %s on the Board", say, cmd)
}

// manualAdviceReasons lists a review's reasons with the deciding ones first:
// an independent reviewer that did not accept comes before the Marshal's own.
func manualAdviceReasons(r marshal.Review) []string {
	if r.Independent != nil && r.Independent.Verdict != marshal.VerdictAccept {
		return append(append([]string{}, r.Independent.Reasons...), r.Reasons...)
	}
	out := append([]string{}, r.Reasons...)
	if r.Independent != nil {
		out = append(out, r.Independent.Reasons...)
	}
	return out
}

func (s *MarshalService) manualReviewReplyReasons(ctx context.Context, runID, taskID string, attempt int, review marshal.Review) []string {
	returns, err := readMarshalReviewReturns(ctx, s.Store, runID)
	if returned := returns[taskID]; err == nil && returned != nil && returned.Attempt == attempt {
		reasons := []string{returned.Reviewer + ": " + returned.Reason}
		if note := storedSameReviewModelNote(review); note != "" {
			reasons = append(reasons, "Review note · "+note)
		}
		return reasons
	}
	reasons := manualAdviceReasons(review)
	if review.Verdict == marshal.VerdictAccept {
		for _, note := range acceptedReviewNotesBesideDrift(review) {
			reasons = append(reasons, "Review note · "+note)
		}
	}
	return reasons
}

// MarshalReviewAttempt identifies the review for the task's current hand-in.
func MarshalReviewAttempt(task marshal.Task) int {
	return 1 + task.EvidenceAttemptBase + taskReturns(task)
}

// ManualReviewOutcome describes the verdict without changing the task state.
func ManualReviewOutcome(verdict marshal.Verdict, state marshal.TaskState) string {
	if marshal.ManualSafeguardsOptional && (state == marshal.HandedIn || state == marshal.Merged) &&
		(verdict == marshal.VerdictReturn || verdict == marshal.VerdictReassign || verdict == marshal.VerdictEscalate) {
		return "review advises changes"
	}
	switch verdict {
	case marshal.VerdictAccept:
		return "review accepted"
	case marshal.VerdictReturn:
		return "review returned for changes"
	case marshal.VerdictReassign:
		return "review reassigned the task"
	case marshal.VerdictEscalate:
		return "review needs your decision"
	default:
		return ""
	}
}

// manualReviewReply says what the review decided and what comes next, from
// the task's state after the review, never a bare verdict code.
func manualReviewReply(taskID string, verdict marshal.Verdict, state marshal.TaskState, reasons []string) string {
	why := ""
	if len(reasons) > 0 {
		text := manualBuildText(strings.Join(strings.Fields(strings.Join(reasons, "; ")), " "), 4000)
		why = " The review said: " + text
		if !strings.HasSuffix(why, ".") && !strings.HasSuffix(why, "…") {
			why += "."
		}
	}
	if state == marshal.HandedIn && marshal.ManualSafeguardsOptional && verdict != marshal.VerdictAccept {
		return fmt.Sprintf("Review of %s advises changes; this is advice only and the hand-in is unchanged.%s Next: %s (%s), or build it again to have the worker act on the advice (%s).", taskID, why, ManualMergeAction, manualNext("merge", taskID), manualNext("build", taskID))
	}
	switch state {
	case marshal.Accepted:
		merge := "merge it"
		if marshal.ManualSafeguardsOptional {
			merge = ManualMergeAction
		}
		return fmt.Sprintf("Review passed: %s is accepted.%s Next: %s (%s).", taskID, why, merge, manualNext("merge", taskID))
	case marshal.Returned, marshal.Reassigned:
		return fmt.Sprintf("Review sent %s back for changes.%s Next: build it again (%s).", taskID, why, manualNext("build", taskID))
	case marshal.Escalated:
		return fmt.Sprintf("The reviewers could not settle %s, so the run waits for you on the Board.%s", taskID, why)
	case marshal.HandedIn:
		return fmt.Sprintf("Review of %s finished and the task waits for your acceptance on the Board.%s", taskID, why)
	}
	words := map[marshal.Verdict]string{marshal.VerdictAccept: "accepted", marshal.VerdictReturn: "sent back", marshal.VerdictReassign: "sent to another worker", marshal.VerdictEscalate: "handed to you"}
	return fmt.Sprintf("Review of %s finished: %s.%s", taskID, firstNonEmpty(words[verdict], "done"), why)
}

// manualCheckWords is the final check's outcome in plain words.
var manualCheckWords = map[verification.Decision]string{
	verification.PartiallySatisfied: "some of the goal's criteria are not proven yet",
	verification.VerificationFailed: "the merged work failed the check",
	verification.Blocked:            "the check could not run",
	verification.NeedsReexecution:   "a task has to be built again",
	verification.NeedsReplan:        "the plan has to change",
	verification.Cancelled:          "the check was cancelled",
}

// workerReason quotes the worker's own last words, if it gave any.
func workerReason(h marshal.HandIn) string {
	for i := len(h.Claims) - 1; i >= 0; i-- {
		if claim := strings.Join(strings.Fields(manualBuildText(h.Claims[i], 4000)), " "); claim != "" {
			return ". The worker said: " + strings.TrimSuffix(claim, ".")
		}
	}
	return ""
}

const explicitBlock = `blocked|denied|refused|restricted|cannot|can['’]t|could not|couldn['’]t|unable|not allowed|not permitted|not authorized`

const directWorkerBlock = `\s*blocked(?:\s+(?:by|on|because)\b|\s*:|[.!?]?\s*$)`

var (
	workerSentenceEnd = regexp.MustCompile(`[.!?][ \t\n]+`)
	workerListPoint   = regexp.MustCompile(`^(?:[-*•+]|[0-9]{1,3}[.)]) `)
	// A direct stop or inability to perform the task outweighs a
	// first-person observation about an unrelated issue.
	// Match "Blocked by ..." or a status label at the sentence start,
	// leaving actions like "Blocked a popup" at fallback priority.
	// A single newline can wrap prose such as "A popup was / blocked by ...".
	// Only restart after a blank line, a Status label or a Markdown heading.
	workerLineBlock = regexp.MustCompile(`(?i)(?:^|\n)(?:status:?|#{1,6} [^\n]+)?\n(` + directWorkerBlock + `)`)
	workerTaskBlock = regexp.MustCompile(`(?i)^` + directWorkerBlock + `|` +
		`\b(?:(?:` + explicitBlock + `)(?: to)? (?:proceed|continue)|(?:build|task|work|implementation|changes?) (?:is |was |are |were )?(?:` + explicitBlock + `))\b`)
	workerSelfBlock = regexp.MustCompile(`(?i)\b(?:i|we)(?:['’](?:m|re)| (?:am|are|was|were))? (?:` + explicitBlock + `)\b`)
	// Keep ambiguous words like "only" tied to a scope or stopping context.
	workerStopTopic  = regexp.MustCompile(`(?i)\b(?:proceed|continue|missing|` + explicitBlock + `)\b`)
	workerScopeTopic = regexp.MustCompile(`(?i)\b(?:scope|permissions?|authori[sz](?:ation|ed?|es)|write access|read-only)\b`)
	workerBlockWords = regexp.MustCompile(`(?i)\b(?:outside|limited|only|` + explicitBlock + `)\b`)
)

func manualNoChangeBuildDetails(h marshal.HandIn) string {
	if marshal.ManualSafeguardsOptional {
		if reason := workerScopeBlocker(h); reason != "" {
			return manualWorkerBuildDetailsWithReason(h, reason)
		}
	}
	return manualWorkerBuildDetails(h)
}

// workerScopeBlocker finds the worker's explanation before the reply preview
// is shortened. The matching sentence still goes through the preview sanitizer.
func workerScopeBlocker(h marshal.HandIn) string {
	return workerBlocker(h, workerScopeTopic)
}

// On a failed check, keep the reason for stopping ahead of a long report.
// The worker can also be blocked by something other than permissions.
func noChangeCheckReason(h marshal.HandIn) string {
	return noChangeReasonForCheck(h, failedCheckPrefix(h))
}

func noChangeReasonForCheck(h marshal.HandIn, prefix string) string {
	// Keep the whole sanitized reply whenever it fits the shorter return
	// preview. Selecting a sentence can lose the cause or its context.
	full := redaction.Private(workerReason(h))
	if len(prefix)+len(full) <= manualFailureLimit {
		return full
	}
	reason := workerScopeBlocker(h)
	if reason == "" {
		reason = workerBlocker(h, workerTaskBlock)
	}
	if reason == "" {
		// An observation about what a tool cannot do can precede the
		// worker's own explanation of why they stopped.
		reason = workerBlocker(h, workerSelfBlock)
	}
	if reason == "" {
		reason = workerBlocker(h, workerStopTopic)
	}
	if reason == "" {
		return full
	}
	return redaction.Private(reason)
}

func workerBlocker(h marshal.HandIn, topic *regexp.Regexp) string {
	for i := len(h.Claims) - 1; i >= 0; i-- {
		claim := h.Claims[i]
		if marshal.ManualSafeguardsOptional {
			claim = redaction.Private(claim)
		}
		// As in RedactApprovalText, mask the entire claim before splitting so
		// a credential spanning lines cannot reach the preview.
		claim = redaction.RedactAll(redaction.StripDiagnosticControls(strings.ReplaceAll(claim, "\r", " ")))
		if strings.TrimSpace(claim) == "" {
			continue
		}
		var found []string
		for _, part := range workerParagraphs(claim) {
			start := 0
			for _, end := range append(workerSentenceEnd.FindAllStringIndex(part, -1), []int{len(part), len(part)}) {
				if reason := blockerSentence(part[start:end[1]], topic); reason != "" && !slices.Contains(found, reason) {
					found = append(found, reason)
				}
				start = end[1]
			}
		}
		return joinBlockers(found)
	}
	return ""
}

// workerSaid is how a quoted worker's sentence begins.
const workerSaid = ". The worker said: "

// blockersMax leaves room for the failed check in front of what is quoted.
const blockersMax = 240

// joinBlockers quotes every sentence that says as clearly as the first why the
// worker stopped, as long as they stay short: which of them is the reason is
// for the reader to see.
func joinBlockers(found []string) string {
	if len(found) == 0 {
		return ""
	}
	out := found[0]
	for _, next := range found[1:] {
		if next = ". " + strings.TrimPrefix(next, workerSaid); len(out)+len(next) <= blockersMax {
			out += next
		}
	}
	return out
}

// workerParagraphs splits a reply where a sentence ends without a full stop: at
// an empty line and before each point of a list. The points under a line such
// as "I cannot continue:" stay with it, because they are its reason. A single
// line break stays, because prose is wrapped with it.
func workerParagraphs(claim string) []string {
	var parts, lines []string
	gap, reasons := false, false
	for _, line := range strings.Split(claim, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			gap = true
			continue
		}
		point := workerListPoint.FindString(line)
		if len(lines) > 0 && (gap || point != "") {
			last := lines[len(lines)-1]
			reasons = reasons && point != "" || strings.HasSuffix(last, ":") && workerBlockWords.MatchString(last)
			if !reasons {
				parts, lines = append(parts, strings.Join(lines, "\n")), nil
			}
		}
		if !reasons {
			line = line[len(point):]
		}
		lines, gap = append(lines, line), false
	}
	return append(parts, strings.Join(lines, "\n"))
}

func blockerSentence(sentence string, topic *regexp.Regexp) string {
	if strings.Contains(sentence, "\n") {
		// Prefer the complete sentence when prose wraps mid-phrase.
		// A heading can otherwise hide a direct blocker on the next line.
		joined := strings.Join(strings.Fields(sentence), " ")
		if !topic.MatchString(joined) {
			if match := workerLineBlock.FindStringSubmatchIndex(sentence); match != nil {
				joined = strings.Join(strings.Fields(sentence[match[2]:]), " ")
			}
		}
		sentence = joined
	}
	if !topic.MatchString(sentence) || !workerBlockWords.MatchString(sentence) {
		return ""
	}
	sentence = strings.Join(strings.Fields(manualBuildText(sentence, 4000)), " ")
	return workerSaid + strings.TrimSuffix(sentence, ".")
}

// assemble appends one observed command for each check result, in the same
// order. The CLI exit and worker-reported actions are outside that list.
func observedCheckExits(h marshal.HandIn) string {
	start := len(h.RuntimeObserved) - len(h.CheckResults)
	if start < 0 {
		return ""
	}
	var exits []string
	for i, check := range h.CheckResults {
		if record := h.RuntimeObserved[start+i]; record.Command == check.Command {
			if record.CheckCouldNotRun() {
				continue
			}
			if record.CheckSkipped() {
				exits = append(exits, manualBuildText(check.Command, 200)+" (not run)")
				continue
			}
			exits = append(exits, fmt.Sprintf("%s (exit %d)", manualBuildText(check.Command, 200), record.ExitCode))
		}
	}
	text := ""
	if len(exits) > 0 {
		text = ". Approved checks recorded " + strings.Join(exits, ", ")
	}
	if unavailable := unavailableCheckCommands(h); len(unavailable) > 0 {
		text += ". Check not run: " + strings.Join(unavailable, ", ")
	}
	return text
}

func unavailableCheckCommands(h marshal.HandIn) []string {
	start := len(h.RuntimeObserved) - len(h.CheckResults)
	if start < 0 {
		return nil
	}
	var unavailable []string
	for i, check := range h.CheckResults {
		if record := h.RuntimeObserved[start+i]; record.Command == check.Command && record.CheckCouldNotRun() {
			unavailable = append(unavailable, fmt.Sprintf("%s (exit %d)", manualBuildText(check.Command, 200), record.ExitCode))
		}
	}
	return unavailable
}

// ManualBuildFailureKey carries the owner's one-line failure on the return event.
const ManualBuildFailureKey = "manual_build_failure"

// ManualRejectedHandInKey marks the evidence receipt that precedes a return.
const ManualRejectedHandInKey = "manual_rejected_hand_in"

type ManualBuildFailure struct {
	TaskID   string
	Reason   string
	Recorded bool
}

func (e *ManualBuildFailure) Error() string {
	return e.TaskID + " build failed: " + e.Reason
}

func manualBuildFailureReason(h marshal.HandIn, fallback string) string {
	if reason := failedBuildCheck(h); reason != "" {
		return reason
	}
	return manualBuildFailureLine(fallback)
}

func unchangedBuildFailureReason(h marshal.HandIn) string {
	return manualBuildFailureReason(h, "the worker stopped without changes"+workerReason(h))
}

func failedBuildCheck(h marshal.HandIn) string {
	prefix := failedCheckPrefix(h)
	if prefix == "" {
		return ""
	}
	if h.ResultCommit == "" || h.Unchanged() {
		return manualBuildFailureLine(prefix + noChangeReasonForCheck(h, prefix))
	}
	return manualBuildFailureLine(prefix + workerReason(h))
}

func failedCheckPrefix(h marshal.HandIn) string {
	// The runtime appends its check records after the worker's own commands.
	start := len(h.RuntimeObserved) - len(h.CheckResults)
	if start < 0 {
		return ""
	}
	for i, check := range h.CheckResults {
		record := h.RuntimeObserved[start+i]
		if check.Passed || record.Command != check.Command {
			continue
		}
		if state, line := classifyCheck(record, driver.DefaultCheckTimeout); state == marshal.OwnerCheckFailed {
			// Leave room for the worker's explanation even when the check is verbose.
			return "check failed: " + manualBuildText(line, 180)
		}
	}
	return ""
}

const manualFailureLimit = 400

func manualBuildFailureLine(reason string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(redactWorkerDiagnostic(reason)), "\n")
	line = strings.Join(strings.Fields(manualBuildText(line, manualFailureLimit)), " ")
	if line != "" && !strings.HasSuffix(line, ".") && !strings.HasSuffix(line, "!") && !strings.HasSuffix(line, "?") && !strings.HasSuffix(line, "…") {
		line += "."
	}
	return line
}

func manualBuildText(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, text)
	if marshal.ManualSafeguardsOptional {
		text = redaction.Private(text)
	}
	return boundedRedacted(stripCheckControl(text), limit)
}

// manualStageReady names what the owner has to do first, instead of a bare
// state refusal from the stage itself.
func manualStageReady(run marshal.Run, stage, taskID string) error {
	unmerged := func() []string {
		var out []string
		for _, t := range run.Tasks {
			if t.State != marshal.Merged && t.State != marshal.Cancelled {
				out = append(out, t.PlanTaskID+" ("+string(t.State)+")")
			}
		}
		return out
	}
	switch stage {
	case "build", "build.skip-tests":
		if i := taskIndex(run, taskID); i >= 0 && run.Tasks[i].State == marshal.Dispatched && marshal.ManualSafeguardsOptional {
			return manualTaskBuilding(taskID, "build it again")
		}
		if i := taskIndex(run, taskID); i >= 0 && run.Tasks[i].State == marshal.Accepted {
			return fmt.Errorf("task %s is accepted. Use /marshal return %s <reason>, then /marshal build %s", taskID, taskID, taskID)
		}
		// A merged task has nothing left to build: say so, and what is
		// left to do, instead of a bare "dispatch is paused".
		if i := taskIndex(run, taskID); i >= 0 && run.Tasks[i].State == marshal.Merged {
			if run.State == marshal.Verifying && standaloneManualRun(run) {
				return fmt.Errorf("task %s is already built and merged; to retry delivery, %s (%s)", taskID, ManualMergeAction, manualNext("merge", taskID))
			}
			return fmt.Errorf("task %s is already built and merged", taskID)
		}
	case "review", "accept-unreviewed", "merge":
		i := taskIndex(run, taskID)
		if i < 0 {
			return fmt.Errorf("there is no task %q in this run", taskID)
		}
		if run.Pause != nil && run.Pause.Code == marshal.CodePlanCheckFix && run.Pause.TaskID == taskID {
			return errors.New("approve the plan check fix before acting on this hand-in")
		}
		if stage != "review" && run.Tasks[i].PlanCheckRecheck {
			return fmt.Errorf("run the revised checks on the hand-in with /marshal review %s", taskID)
		}
		if line := run.Tasks[i].DoesNotCompile(); line != "" {
			return errors.New(line + "; " + marshal.DoesNotCompileAction(taskID))
		}
		state := run.Tasks[i].State
		want := marshal.HandedIn
		if stage == "merge" {
			want = marshal.Accepted
			if state == marshal.HandedIn && marshal.ManualSafeguardsOptional {
				return nil // the merge order accepts the hand-in
			}
		}
		if state == want {
			return nil
		}
		if state == marshal.Dispatched && marshal.ManualSafeguardsOptional {
			if stage == "merge" {
				return manualTaskBuilding(taskID, manualMergeEffect(run, taskID))
			}
			return manualTaskBuilding(taskID, stage+" it")
		}
		switch state {
		case marshal.Queued:
			return fmt.Errorf("task %s has not been built yet: /marshal build %s", taskID, taskID)
		case marshal.Returned, marshal.Reassigned:
			return fmt.Errorf("task %s was returned, so its earlier hand-in is not up for %s; build it again: /marshal build %s", taskID, stage, taskID)
		case marshal.HandedIn:
			return fmt.Errorf("task %s is waiting for review: /marshal review %s", taskID, taskID)
		case marshal.Accepted:
			if marshal.ManualSafeguardsOptional {
				return fmt.Errorf("task %s is already accepted. To rebuild it, use /marshal return %s <reason>, then /marshal build %s. Next: %s (%s)", taskID, taskID, taskID, manualMergeEffect(run, taskID), manualNext("merge", taskID))
			}
			return fmt.Errorf("task %s is already accepted. To rebuild it, use /marshal return %s <reason>, then /marshal build %s. To deliver it, use /marshal merge %s", taskID, taskID, taskID, taskID)
		case marshal.Merged:
			return fmt.Errorf("task %s is already merged", taskID)
		}
		return fmt.Errorf("task %s is %s, not ready for %s", taskID, state, stage)
	case "check", "close":
		if run.State == marshal.Verifying || run.Pause != nil && run.Pause.ResumeState == marshal.Verifying {
			return nil
		}
		if left := unmerged(); len(left) > 0 {
			if marshal.ManualSafeguardsOptional {
				return fmt.Errorf("merge every task before %s (/marshal merge <task>), or drop the ones you do not want (/marshal drop <task>); not merged yet: %s", stage, strings.Join(left, ", "))
			}
			return fmt.Errorf("merge every task before %s; not merged yet: %s", stage, strings.Join(left, ", "))
		}
	}
	return nil
}

// manualIntegrationReusedHead reads the completed integration's journal event.
func (s *MarshalService) manualIntegrationReusedHead(ctx context.Context, runID, taskID string) (bool, error) {
	history, err := s.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		return false, err
	}
	for _, e := range slices.Backward(history) {
		if e.Type == events.EventTypeMarshalTaskMerged && e.TaskID == taskID {
			return marshal.IntegrationReusedHead(e), nil
		}
	}
	return false, nil
}

// manualReturnReason is why taskID was last sent back, in plain words, or
// "" when no return names a reason. A merge that sends a task back records
// the refusal on its return event (returnUnmergeable).
func (s *MarshalService) manualReturnReason(ctx context.Context, runID, taskID string) string {
	e := s.manualReturnDecision(ctx, runID, taskID)
	if refused, ok := e.Data["merge_refused"].(string); ok && strings.TrimSpace(refused) != "" {
		return plainMergeRefusal(refused)
	}
	reasons, _ := e.Data["return_reasons"].([]any)
	if len(reasons) == 0 {
		if r, ok := e.Data["reason"].(string); ok {
			reasons = []any{r}
		}
	}
	var out []string
	for _, r := range reasons {
		if text, ok := r.(string); ok && strings.TrimSpace(text) != "" {
			out = append(out, plainMergeRefusal(text))
		}
	}
	return strings.Join(out, "; ")
}

// TaskReturnReason is why t was last sent back, or "" when it never was or no
// return names a reason.
func (s *MarshalService) TaskReturnReason(ctx context.Context, runID string, t marshal.Task) string {
	if taskReturns(t) == 0 {
		return ""
	}
	return s.manualReturnReason(ctx, runID, t.PlanTaskID)
}

func (s *MarshalService) manualReturnDecision(ctx context.Context, runID, taskID string) events.Event {
	history, err := s.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		return events.Event{}
	}
	for i := len(history) - 1; i >= 0; i-- {
		e := history[i]
		if e.TaskID != taskID || e.Type != events.EventTypeMarshalTaskReturned && e.Type != events.EventTypeMarshalTaskReassigned && e.Type != events.EventTypeMarshalEscalated {
			continue
		}
		return e
	}
	return events.Event{}
}

func missingCheckDependency(output string) bool {
	for raw := range strings.SplitSeq(output, "\n") {
		line := strings.ToLower(strings.TrimSpace(raw))
		if strings.HasPrefix(line, "[marshal] ") {
			continue
		}
		if strings.Contains(line, "cannot find module") || strings.Contains(line, "command not found") || strings.HasSuffix(line, ": not found") || strings.Contains(line, "executable file not found") {
			return true
		}
	}
	return false
}

// plainMergeRefusal words a merge refusal for the owner: no internal codes.
func plainMergeRefusal(reason string) string {
	reason = strings.TrimSpace(reason)
	reason = strings.TrimPrefix(reason, "merge refused: ")
	reason = strings.TrimPrefix(reason, ErrStaleBase.Error()+": ")
	if _, file, ok := strings.Cut(reason, "the integration head also changed "); ok {
		file, merged, named := strings.Cut(file, ": ")
		if merged, _, ok := strings.Cut(merged, " was merged meanwhile"); named && ok {
			return merged + " merged before it and also changed " + file + ", so the two changes conflict"
		}
		return "a task merged before it also changed " + file + ", so the two changes conflict"
	}
	if strings.Contains(reason, "is not in the integration history") {
		return "it was built on work that is no longer in this run's merged work"
	}
	if check, ok := strings.CutPrefix(reason, strings.TrimPrefix(mergeCheckRefused, "merge refused: ")); ok {
		if why, ok := strings.CutPrefix(check, mergeCheckNotRunWord); ok {
			return "check not run: " + strings.TrimSuffix(redactWorkerDiagnostic(why), ".")
		}
		check = redactWorkerDiagnostic(check)
		if command, output, ok := strings.Cut(check, mergeCheckOnHead); ok {
			// The whole output: it is what tells the owner what to fix.
			reason = "its check " + command + " on the work merged so far"
			if output = strings.TrimSpace(stripCheckoutPaths(output)); output == "" {
				return reason + ", with no output"
			}
			output = strings.TrimSuffix(output, ".")
			hint := ""
			if missingCheckDependency(output) {
				hint = "\n" + `The check runs in a clean checkout of the hand-in; see "Where checks run" in the docs.`
			}
			if line := checkReasonLine(output); line != "" && (hint != "" || line != strings.Join(strings.Fields(output), " ")) {
				// The failing line on its own line, then the whole output.
				return reason + ".\nWhat failed: " + line + hint + "\nThe check's output: " + output
			}
			return reason + ". The check's output: " + output
		}
	}
	// The reason is given whole: a reason cut short hid what to fix.
	return strings.TrimSuffix(reason, ".")
}

// MergeRefusalWords is a merge refusal in fixed words for the planner's task
// states: "conflict with order-2" for a conflict with a task merged first. No
// tool or Git output is quoted.
func MergeRefusalWords(reason string) string {
	if _, file, ok := strings.Cut(reason, "the integration head also changed "); ok {
		if _, merged, named := strings.Cut(file, ": "); named {
			if merged, _, ok := strings.Cut(merged, " was merged meanwhile"); ok && strings.TrimSpace(merged) != "" {
				return "conflict with " + strings.TrimSpace(merged)
			}
		}
		return "conflict with a task merged before it"
	}
	plain := plainMergeRefusal(reason)
	switch {
	case strings.HasPrefix(plain, "check not run"):
		return "its check could not run"
	case strings.HasPrefix(plain, "its check "):
		return "its check failed on the work merged so far"
	case strings.Contains(plain, "no longer in this run's merged work"):
		return "built on work no longer in the run"
	case strings.Contains(plain, ".gitattributes"):
		return "it declares a merge driver"
	case strings.HasPrefix(plain, strings.TrimPrefix(mergeBuildFailed, "merge refused: ")):
		return "the merged result does not build"
	case strings.HasPrefix(plain, strings.TrimPrefix(mergeBuildNotRun, "merge refused: ")):
		return "the merged result could not be built"
	}
	return "the changes conflict"
}

// MergeRefusals is, per task, the last merge refusal the events record on a
// return, in MergeRefusalWords. A task that merged afterwards keeps it, so
// the planner sees that a merge was refused first.
func MergeRefusals(history []events.Event) map[string]string {
	out := map[string]string{}
	for _, e := range history {
		if e.TaskID == "" || e.Type != events.EventTypeMarshalTaskReturned && e.Type != events.EventTypeMarshalTaskReassigned && e.Type != events.EventTypeMarshalEscalated {
			continue
		}
		if reason, _ := e.Data["merge_refused"].(string); strings.TrimSpace(reason) != "" {
			out[e.TaskID] = MergeRefusalWords(reason)
		}
	}
	return out
}

// RefusedMergeWords prefixes a task's state words with its refused merge:
// "merge refused (conflict with order-2), rebuilt, merged". Words are the
// state alone when no refusal is recorded.
func RefusedMergeWords(refusal string, merged bool, words string) string {
	switch {
	case refusal == "":
		return words
	case merged:
		return "merge refused (" + refusal + "), rebuilt, merged"
	}
	return "merge refused (" + refusal + "), " + words
}

// manualOneLine puts a reason on one line, whole:the Activity shows one
// line for a step, so the output of a check must not end at its first line.
func manualOneLine(text string) string {
	return manualBuildText(strings.Join(strings.Fields(text), " "), 16000)
}
