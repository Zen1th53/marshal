package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// MarshalObserver receives the run after every step, so a surface can show
// progress without polling the store.
type MarshalObserver func(marshal.Run)

// BriefContext is what a worker's brief needs beyond its approved task.
type BriefContext struct {
	// Control is the run's approved control level.
	Control marshal.Control
	// Returned lists why earlier attempts at the task were sent back, oldest
	// first, so rework starts from the reasons instead of repeating them.
	Returned                []string
	OwnerReworkRequirements []string
	// FailedChecks carries the runtime's own output of each check that failed
	// on the newest returned attempt, bounded, so rework starts from the exact
	// failure rather than a summary of it.
	FailedChecks []string
	// FailedCheckCount is how many checks failed on that attempt, including
	// those FailedChecks leaves out past its bound.
	FailedCheckCount int
	// Requirements, Index and Note come from the approved plan pack: what
	// the person asked for, how the tasks fit together, and this task's own
	// note. They are empty for a run drafted without a pack.
	Requirements, Index, Note string
	// ManualFileScope makes the approved task the source of write authority.
	ManualFileScope bool
	// ArchitectureContext is the accepted contract slice for this task. Brief
	// renderers carry it alongside Note, inside their own text or JSON format.
	ArchitectureContext string
	// Memory holds bounded project-memory recall relevant to the task.
	Memory []model.MemoryRecordV2
	// MemoryContext is the bounded, authorized Extreme worker memory contribution.
	MemoryContext string
	MemoryStatus  string
	// MandatoryMemory is the owner-confirmed decisions, requirements and
	// preferences a worker must follow, rendered within its own cap. It is
	// empty for governed-mode workers of a bound plan, which receive every
	// mandatory record whole through the required project packet instead.
	// MandatoryMemoryIDs names the records it carries, so the prompt budget
	// can compact it to an ID list instead of dropping it.
	MandatoryMemory    string
	MandatoryMemoryIDs []string
}

// MarshalBrief produces the instruction a worker receives for a task.
type MarshalBrief func(marshal.Task, BriefContext) string

func (s *MarshalService) briefContextFromTask(ctx context.Context, runID string, run marshal.Run, t marshal.Task, baseResolved bool) (BriefContext, error) {
	manual := run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
	bc := BriefContext{Control: run.TaskControl(t), ManualFileScope: marshal.ManualSafeguardsOptional && manual && t.Mode != marshal.Governed}
	if !bc.ManualFileScope {
		architecture, required, err := s.taskArchitectureSlice(ctx, t)
		if err != nil {
			if !manual {
				return bc, fmt.Errorf("task %s: %w", t.PlanTaskID, err)
			}
			architecture = "ARCHITECTURE FOR THIS TASK: refused: " + err.Error() + "\n"
		}
		if required {
			if s.defersArchitecture(ctx, run) {
				architecture = advisoryTaskArchitecture(architecture)
			}
			bc.ArchitectureContext = architecture
		}
	}
	if run.Pack != nil {
		bc.Requirements, bc.Index, bc.Note = run.Pack.Requirements, run.Pack.Index, run.Pack.Tasks[t.PlanTaskID]
	}
	if err := s.addWorkerMemory(ctx, runID, run, t, baseResolved, &bc); err != nil {
		return bc, err
	}
	returned, err := s.taskReturnReasons(ctx, runID, t)
	if err != nil {
		return bc, err
	}
	if err := s.loadOwnerReworkRequirements(ctx, runID, run, &t); err != nil {
		return bc, err
	}
	bc.OwnerReworkRequirements = t.OwnerReworkRequirements
	bc.Returned = slices.DeleteFunc(returned, func(reason string) bool { return slices.Contains(t.OwnerReworkRequirements, reason) })
	failed, failedCount, err := s.lastFailedChecks(ctx, runID, t)
	if err != nil {
		return bc, err
	}
	bc.FailedChecks, bc.FailedCheckCount = failed, failedCount
	return bc, nil
}

// Bounds for the failing check output carried into a rework brief.
const (
	failedCheckMax       = 4
	failedCheckTailBytes = 2048
)

// lastFailedChecks reads the hand-in of the task's newest returned attempt
// and renders each check that failed there with its exit code and the tail
// of its runtime-observed output, plus how many checks failed in all. A
// missing hand-in carries nothing.
func (s *MarshalService) lastFailedChecks(ctx context.Context, runID string, t marshal.Task) ([]string, int, error) {
	returns := taskReturns(t)
	if returns == 0 || s.Store == nil {
		return nil, 0, nil
	}
	stored, err := s.Store.GetMarshalHandIn(ctx, runID, t.PlanTaskID, returns+t.EvidenceAttemptBase)
	if errors.Is(err, model.ErrNotFound) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	out, total := failedCheckOutput(stored.Value)
	return out, total, nil
}

// failedCheckMoreNote ends the rendered failing checks when more failed than
// failedCheckMax.
const failedCheckMoreNote = "(more checks failed; inspect the stored hand-in for their output)"

// failedCheckOutputPrefix starts every line of recorded check output in a
// brief, so output cannot pass itself off as brief text.
const failedCheckOutputPrefix = "| "

// failedCheckOutput renders the failing checks of one hand-in: the command,
// its exit code and the last failedCheckTailBytes of its output, and returns
// how many checks failed in all. Output is untrusted: secrets are redacted,
// control characters dropped and every line fenced with
// failedCheckOutputPrefix.
func failedCheckOutput(h marshal.HandIn) ([]string, int) {
	var out []string
	total := 0
	for _, check := range h.CheckResults {
		if check.Passed {
			continue
		}
		total++
		if len(out) > failedCheckMax {
			continue
		}
		if len(out) == failedCheckMax {
			out = append(out, failedCheckMoreNote)
			continue
		}
		record := marshal.CommandRecord{Command: check.Command, ExitCode: -1}
		for i := len(h.RuntimeObserved) - 1; i >= 0; i-- {
			if h.RuntimeObserved[i].Command == check.Command {
				record = h.RuntimeObserved[i]
				break
			}
		}
		output := strings.TrimSpace(redactWorkerDiagnostic(record.Output))
		if len(output) > failedCheckTailBytes {
			output = "..." + trimUTF8Suffix(output, failedCheckTailBytes)
		}
		if output == "" {
			output = "(no output recorded)"
		}
		output = failedCheckOutputPrefix + strings.ReplaceAll(output, "\n", "\n"+failedCheckOutputPrefix)
		out = append(out, fmt.Sprintf("$ %s (exit %d)\n%s", RedactApprovalText(redactWorkerDiagnostic(check.Command)), record.ExitCode, output))
	}
	return out, total
}

// redactWorkerDiagnostic preserves the structure of check and provider output.
func redactWorkerDiagnostic(text string) string {
	return redaction.Diagnostic(stripCheckControl(text))
}

// stripCheckControl drops control characters from check output, keeping
// newlines and tabs; a carriage return is dropped.
func stripCheckControl(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, s)
}

// taskReturnReasons lists why earlier attempts at the task were returned,
// oldest first, from durable return events, falling back to reviews for
// attempts recorded before return events carried their own reasons.
func (s *MarshalService) taskReturnReasons(ctx context.Context, runID string, t marshal.Task) ([]string, error) {
	var out []string
	attempts := taskReturns(t)
	history, err := s.marshalDecisionsResolved(ctx, runID)
	if err != nil {
		return nil, err
	}
	returns := map[string][]string{}
	for _, event := range history {
		if event.TaskID != t.PlanTaskID || event.Data["return_attempt"] == nil || event.Type == events.EventTypeMarshalReviewAdvisedChanges {
			continue
		}
		data, err := json.Marshal(event.Data["return_reasons"])
		if err != nil {
			return nil, err
		}
		var reasons []string
		if err := json.Unmarshal(data, &reasons); err != nil {
			return nil, err
		}
		returns[fmt.Sprint(event.Data["return_attempt"])] = reasons
	}
	for attempt := 1 + t.EvidenceAttemptBase; attempt <= attempts+t.EvidenceAttemptBase; attempt++ {
		if reasons, ok := returns[fmt.Sprint(attempt)]; ok {
			out = append(out, reasons...)
			continue
		}
		review, err := s.Store.GetMarshalReview(ctx, runID, t.PlanTaskID, attempt)
		if errors.Is(err, model.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, review.Value.Reasons...)
		if review.Value.Independent != nil {
			out = append(out, review.Value.Independent.Reasons...)
		}
	}
	return out, nil
}

// Older Manual runs recorded explicit owner returns in the decision stream.
func (s *MarshalService) loadOwnerReworkRequirements(ctx context.Context, runID string, run marshal.Run, t *marshal.Task) error {
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual || len(t.OwnerReworkRequirements) != 0 || taskReturns(*t) == 0 {
		return nil
	}
	history, err := s.marshalDecisionsResolved(ctx, runID)
	if err != nil {
		return err
	}
	for _, event := range history {
		by, _ := event.Data["returned_by"].(string)
		reason, _ := event.Data["reason"].(string)
		attempt, _ := strconv.Atoi(fmt.Sprint(event.Data["return_attempt"]))
		if event.TaskID == t.PlanTaskID && by != "" && reason != "" && attempt > t.EvidenceAttemptBase && attempt <= t.EvidenceAttemptBase+taskReturns(*t) {
			t.OwnerReworkRequirements = append(t.OwnerReworkRequirements, reason)
		}
	}
	return nil
}

// Execute drives an approved run to the next point that needs a person:
// merge accepted work by dependency order, review hand-ins, dispatch ready tasks
// within the worker limits, and verify the integrated result.
//
// Workers run in parallel up to the worker limits. A committed hand-in
// frees a slot for dispatch immediately. Collection and review keep their
// state changes in the same ordered writer stream.
//
// Execute drives the run until it stops, closes or ctx ends. Default Auto
// waits at the verified delivery card with the same execution reservation.
func (s *MarshalService) Execute(ctx context.Context, runID string, brief MarshalBrief, observe MarshalObserver) (marshal.Run, error) {
	return s.execute(ctx, runID, brief, observe, control.MarshalResume{})
}

func (s *MarshalService) execute(ctx context.Context, runID string, brief MarshalBrief, observe MarshalObserver, recovery control.MarshalResume) (marshal.Run, error) {
	if brief == nil {
		return marshal.Run{}, fmt.Errorf("marshal execute: no brief for workers")
	}
	w := s.runWriter(runID)
	executionID, _ := model.NewID("execution-")
	if activeID, started := w.startExecution(executionID); !started {
		run, err := s.Snapshot(ctx, runID)
		if err == nil && activeID != "" {
			run.ExecutionID = activeID
		}
		return run, err
	}
	w.mu.Lock()
	defer func() { w.endExecution(); w.mu.Unlock() }()
	ctx = context.WithValue(ctx, runWriterContextKey{}, w)
	// A provider is checked once in this Execute call, however many rounds
	// and tasks route work to it.
	ctx = withFirstUseMemo(ctx)
	if run, rev, err := s.load(ctx, runID); err == nil {
		if err := run.AutoRunLocked(); err != nil {
			return run, err
		}
		if recovery.StalledTask != "" {
			if recovery != StalledTaskRetry(run) {
				return run, model.ErrConflict
			}
			if err := s.executionAdmission(ctx, runID, "", run); err != nil {
				return run, err
			}
		}
		if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
			return run, ErrManualStageRequiresOwner
		}
		run.ExecutionID = executionID
		if err = s.save(ctx, runID, run, rev); err != nil {
			return run, err
		}
	} else {
		return run, err
	}
	current := func() (marshal.Run, error) {
		run, _, err := s.load(ctx, runID)
		if err == nil && observe != nil {
			observe(run)
		}
		return run, err
	}
	for round := 0; ; round++ {
		if err := s.runCommandSafePoint(ctx, runID); err != nil {
			err = s.pauseStageFailure(ctx, runID, "commands", err)
			run, _, _ := s.readRun(context.WithoutCancel(ctx), runID)
			return run, err
		}
		run, err := current()
		if err != nil {
			return run, err
		}
		// Every round either changes a task's state or stops. The bound
		// includes recorded infrastructure failures, whose retries have
		// their own policy. Reaching it means something else loops; the
		// run is handed to the user instead of spending more budget.
		if round > marshalMaxRounds(run) {
			if err := s.escalateWithDetail(ctx, runID, "", marshal.CodeRunStalled, "the run stopped making progress", stalledRunDetail(run, round)); err != nil {
				return run, err
			}
			return current()
		}
		if err := ctx.Err(); err != nil {
			return run, err
		}
		switch run.State {
		case marshal.AwaitingUser, marshal.Closed, marshal.Drafting:
			return run, nil
		case marshal.Verifying:
			// The person paused part of the run and has not resumed it:
			// the run waits, as paused, before its final check.
			if waited, err := s.waitPausedExecution(ctx, runID, run); err != nil {
				return run, err
			} else if waited {
				round--
				continue
			}
			finished, err := s.finish(ctx, runID, current, observe)
			if finished.CanFixFinalCheck() && ctx.Err() == nil {
				if _, fixErr := s.addFinalFix(ctx, runID, finished.Pause.NoticeID); fixErr != nil {
					return finished, fixErr
				}
				continue
			}
			if errors.Is(err, errOwnerDeliveryChanged) {
				continue
			}
			var architecture *architectureDeliveryWait
			if !errors.As(err, &architecture) {
				return finished, err
			}
			if err := s.waitForDeliveryArchitecture(ctx, runID, finished, architecture, observe); err != nil {
				return finished, err
			}
			round--
			continue
		}
		progressed, err := s.mergeAccepted(ctx, runID, run)
		if err != nil || progressed {
			if err != nil {
				err = s.pauseStageFailure(ctx, runID, "merge", err)
				if after, readErr := current(); readErr == nil {
					run = after
				}
				return run, err
			}
			continue
		}
		progressed, err = s.reviewHandedIn(ctx, runID, run, observe)
		if err != nil || progressed {
			if err != nil {
				err = s.pauseStageFailure(ctx, runID, "review", err)
				if after, readErr := current(); readErr == nil {
					run = after
				}
				return run, err
			}
			continue
		}
		// An approval that expired unanswered is cleared before dispatch,
		// so its task relaunches in this round beside its siblings instead
		// of waiting until nothing else can move.
		if cleared, err := s.clearExpiredProcess05WaitsBeforeDispatch(ctx, runID); err != nil {
			after, _ := current()
			return after, err
		} else if cleared {
			continue
		}
		var holds <-chan struct{}
		if s.HoldChanged != nil {
			holds = s.HoldChanged()
		}
		launched, err := s.dispatchReady(ctx, runID, run, brief)
		s.markDispatchLive(runID, launched)
		if err != nil {
			// Workers already launched in this round are still running;
			// collect them so none is left without a hand-in.
			err = errors.Join(err, s.collectAndReview(ctx, runID, launched, observe, current, nil))
			err = s.pauseStageFailure(ctx, runID, "dispatch", err)
			after, _ := current()
			return after, err
		}
		if len(launched) == 0 {
			// A change during dispatch can open work for the next round.
			if after, _, err := s.load(ctx, runID); err == nil && (after.State != run.State ||
				providerCheckStops(after) > providerCheckStops(run) ||
				!slices.EqualFunc(after.Tasks, run.Tasks, func(a, b marshal.Task) bool { return a.OwnerDropped == b.OwnerDropped })) {
				// A task a failed provider check stopped is no longer ready:
				// the next round selects the batch again, so a ready task on
				// another provider still launches.
				continue
			}
			// Tasks waiting for their own approvals were passed by; once
			// nothing else can move, the run waits for those decisions.
			if again, err := s.pausePrivateProcess05Waits(ctx, runID); err != nil {
				after, _ := current()
				return after, err
			} else if again {
				continue
			}
			// A task the owner's change holds can still run once the hold
			// is released: wait for that instead of ending the run. The
			// wait does not use up a round.
			if waited, err := s.waitHeldTasks(ctx, runID, run, holds); err != nil {
				after, _ := current()
				return after, err
			} else if waited {
				round--
				continue
			}
			if adm, ok := s.admissionHold(runID); ok {
				return run, &AdmissionHoldError{RunID: runID, Admission: adm}
			}
			// Nothing else can move: the run waits on the retry card of the
			// task a failed provider check stopped.
			if paused, err := s.pauseRunOnProviderCheck(ctx, runID); err != nil {
				after, _ := current()
				return after, err
			} else if paused {
				after, _ := current()
				return after, nil
			}
			return run, fmt.Errorf("marshal run %s cannot progress: no task is ready, handed in or accepted", runID)
		}
		// The launched tasks are dispatched now: show them working while
		// their workers run, not as the queued tasks this round started from.
		if observe != nil {
			_, _ = current()
		}
		if err := s.collectAndReview(ctx, runID, launched, observe, current, s.rollingRefill(runID, brief)); err != nil {
			err = s.pauseStageFailure(ctx, runID, "dispatch", err)
			after, _ := current()
			return after, err
		}
	}
}

// StalledTaskRetry finds a ready rework task in a run with no work in flight
// or owner decision. The Board times the stall and the writer checks the
// same attempt again before restarting dispatch.
func StalledTaskRetry(run marshal.Run) control.MarshalResume {
	switch run.State {
	case marshal.Approved, marshal.Dispatching, marshal.Reviewing:
	default:
		return control.MarshalResume{}
	}
	if run.Pause != nil || run.Operation != nil || run.CommandFence != "" || run.Settings.EffectiveWorkMode() == marshal.WorkModeManual ||
		slices.ContainsFunc(run.Slots, func(slot marshal.WorkerSlot) bool { return slot.Active() }) {
		return control.MarshalResume{}
	}
	var retry control.MarshalResume
	for _, t := range run.Tasks {
		switch t.State {
		case marshal.Returned, marshal.Reassigned:
			if retry.StalledTask == "" && marshalDepsMerged(run, t) {
				retry = control.MarshalResume{StalledTask: t.PlanTaskID, StalledAttempt: TaskAttempt(t)}
			}
		case marshal.Queued, marshal.Merged, marshal.Cancelled:
		default:
			return control.MarshalResume{}
		}
	}
	return retry
}

// collectAndReview collects completed workers and reviews their results.
// Refill can start eligible work as each worker frees its slot.
func (s *MarshalService) collectAndReview(ctx context.Context, runID string, launched []MarshalDispatch, observe MarshalObserver, current func() (marshal.Run, error), refill rollingRefill) error {
	return s.collectBatchCommands(ctx, runID, launched, observe, current, len(launched) > 1 || refill != nil, refill)
}

// rollingRefill admits and launches work into worker slots freed during
// collection. It returns the workers it started, which join collection.
type rollingRefill func(ctx context.Context) ([]MarshalDispatch, error)

// rollingRefill uses ordinary admission after a successful collection.
// Direct workers hold their slot through Dispatched; supervised workers also
// have a durable reservation. Neither may be replaced before collection
// has committed its result and settled its attempt.
func (s *MarshalService) rollingRefill(runID string, brief MarshalBrief) rollingRefill {
	return func(ctx context.Context) ([]MarshalDispatch, error) {
		run, _, err := s.load(ctx, runID)
		if err != nil {
			return nil, err
		}
		if run.State == marshal.AwaitingUser || run.CommandFence != "" || s.pauseHolds(runID, run) {
			return nil, nil
		}
		// An approval that expired unanswered is cleared first, as at the
		// start of a round, so one dispatch pass never reworks it twice.
		if cleared, err := s.clearExpiredProcess05WaitsBeforeDispatch(ctx, runID); err != nil {
			return nil, err
		} else if cleared {
			if run, _, err = s.load(ctx, runID); err != nil {
				return nil, err
			}
		}
		more, err := s.dispatchReady(context.WithValue(ctx, rollingRefillKey{}, true), runID, run, brief)
		s.markDispatchLive(runID, more)
		return more, err
	}
}

// rollingRefillKey marks a dispatch round started during collection: it
// never waits for a provider's recovery pace, since that would delay
// collecting the workers still running.
type rollingRefillKey struct{}

// The writer serializes collection, command effects and review verdicts.
// Model turns and worker completion waits run outside it.
func (s *MarshalService) collectBatchCommands(ctx context.Context, runID string, launched []MarshalDispatch, observe MarshalObserver, current func() (marshal.Run, error), review bool, refill rollingRefill) error {
	var errs []error
	var reviewQueue []string
	pending := append([]MarshalDispatch(nil), launched...)
	w, _ := ctx.Value(runWriterContextKey{}).(*runWriter)
	var wake <-chan struct{}
	var finished chan error
	if w != nil {
		wake = w.wake
		finished = make(chan error)
	}
	active := 0
	reviewTask := func(ctx context.Context, taskID string) error {
		err := s.reviewCollectedDispatch(ctx, runID, taskID, observe)
		if observe != nil {
			_, _ = current()
		}
		if err != nil {
			return fmt.Errorf("review %s: %w", taskID, err)
		}
		return nil
	}
	for len(pending) > 0 || len(reviewQueue) > 0 || active > 0 {
		if err := s.runCommandSafePoint(ctx, runID); err != nil {
			errs = append(errs, err)
		}
		if len(reviewQueue) > 0 {
			run, _, err := s.load(ctx, runID)
			switch {
			case err != nil:
				errs = append(errs, err)
				reviewQueue = nil
			case ctx.Err() != nil || run.State == marshal.AwaitingUser || run.CommandFence != "":
				reviewQueue = nil
			case w == nil:
				for _, id := range reviewQueue {
					errs = append(errs, reviewTask(ctx, id))
				}
				reviewQueue = nil
			default:
				// A refused or interrupted launch can return successfully from
				// collection and be refilled immediately. Discard its queue entry
				// before collecting the replacement, or both may review that hand-in.
				reviewQueue = slices.DeleteFunc(reviewQueue, func(id string) bool {
					i := taskIndex(run, id)
					return i >= 0 && run.Tasks[i].State != marshal.HandedIn
				})
				for slots := s.reviewCap(ctx, run) - active; slots > 0 && len(reviewQueue) > 0; slots-- {
					taskID := reviewQueue[0]
					reviewQueue = reviewQueue[1:]
					active++
					go func() {
						w.mu.Lock()
						err := reviewTask(context.WithValue(ctx, reviewWriterContextKey{}, w), taskID)
						w.mu.Unlock()
						finished <- err
					}()
				}
			}
		}
		if len(pending) == 0 && active == 0 {
			break
		}
		var cancelled <-chan struct{}
		if len(pending) > 0 {
			cancelled = ctx.Done()
		}
		const workerCase = 3
		cases := []reflect.SelectCase{
			{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(cancelled)},
			{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(wake)},
			{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(finished)},
		}
		count := len(pending)
		if !review {
			count = min(count, 1)
		}
		index := -1
		for i := 0; i < count; i++ {
			if pending[i].Handle == nil || pending[i].Handle.Done() == nil {
				index = i
				break
			}
			cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(pending[i].Handle.Done())})
		}
		if index < 0 {
			if w != nil {
				w.mu.Unlock()
			}
			chosen, result, _ := reflect.Select(cases)
			if w != nil {
				w.mu.Lock()
			}
			switch chosen {
			case 0:
				index = 0
			case 1:
				continue
			case 2:
				active--
				if !result.IsNil() {
					errs = append(errs, result.Interface().(error))
				}
				continue
			default:
				index = chosen - workerCase
			}
		}
		// A queued decision gets a safe point before the next collection write.
		if err := s.drainRunCommands(ctx, runID); err != nil {
			errs = append(errs, err)
		}
		d := pending[index]
		pending = append(pending[:index], pending[index+1:]...)
		run, _, err := s.readRun(context.WithoutCancel(ctx), runID)
		if i := taskIndex(run, d.TaskID); err == nil && i >= 0 && run.Tasks[i].OwnerDropped && marshal.TaskDropped(run, run.Tasks[i]) {
			s.clearDispatchLive(runID, d.TaskID)
			if d.Driver.Mode() == marshal.Native {
				s.runtime.workerQuotaFinished(d.Handle.Request().Task.Worker)
			}
			if observe != nil {
				_, _ = current()
			}
			continue
		}
		_, err = s.CollectHandIn(ctx, runID, d)
		s.clearDispatchLive(runID, d.TaskID)
		if err != nil {
			errs = append(errs, fmt.Errorf("collect %s: %w", d.TaskID, err))
		} else if review {
			reviewQueue = append(reviewQueue, d.TaskID)
			if refill != nil && len(errs) == 0 {
				more, refillErr := refill(ctx)
				pending = append(pending, more...)
				if refillErr != nil {
					errs = append(errs, fmt.Errorf("refill: %w", refillErr))
				}
			}
		}
		if observe != nil {
			_, _ = current()
		}
	}
	if err := s.drainRunCommands(context.WithoutCancel(ctx), runID); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// mergeAccepted merges accepted tasks. A run that merges in plan order stops
// at the first task that is not yet accepted; any other run merges each
// accepted task whose dependencies are merged.
func (s *MarshalService) mergeAccepted(ctx context.Context, runID string, run marshal.Run) (bool, error) {
	if !mergeInPlanOrder(run) {
		return s.mergeReady(ctx, runID, run)
	}
	progressed := false
	for _, i := range integrationTaskOrder(run) {
		t := run.Tasks[i]
		if t.State == marshal.Merged || t.State == marshal.Cancelled {
			continue
		}
		if t.State != marshal.Accepted {
			break
		}
		if err := s.Merge(ctx, runID, t.PlanTaskID); err != nil {
			return progressed, err
		}
		progressed = true
	}
	return progressed, nil
}

// reviewHandedIn reviews every hand-in. The Marshal model's usage on a
// review is not measured, so it is charged as unknown, never as zero.
func (s *MarshalService) reviewHandedIn(ctx context.Context, runID string, run marshal.Run, observe MarshalObserver) (bool, error) {
	if run.CommandFence != "" {
		return false, nil
	}
	var tasks []string
	for _, t := range run.Tasks {
		if t.State == marshal.HandedIn {
			tasks = append(tasks, t.PlanTaskID)
		}
	}
	if len(tasks) == 0 {
		return false, nil
	}
	return true, s.reviewBatch(ctx, run, tasks, func(ctx context.Context, taskID string) error {
		current, _, err := s.load(ctx, runID)
		if err != nil || current.State == marshal.AwaitingUser || current.CommandFence != "" {
			return err
		}
		return s.reviewAutomatically(ctx, runID, taskID, unknownMarshalCharge(), observe)
	})
}

// dispatchReady launches every task whose dependencies are merged, up to the
// concurrency the worker limits allow.
//
// A task marked for reassignment first moves to a different worker; with no
// other worker available it is escalated. A worker whose harness MARSHAL
// cannot show it governs is not launched at all: its work could not be
// accepted, so running it would only spend the budget. The task is escalated
// with the governance reasons instead.
func (s *MarshalService) dispatchReady(ctx context.Context, runID string, run marshal.Run, brief MarshalBrief) ([]MarshalDispatch, error) {
	var launched []MarshalDispatch
	var order []int
	if serialProcess05Base(run) {
		order = integrationTaskOrder(run)
	} else {
		order = make([]int, len(run.Tasks))
		for i := range order {
			order[i] = i
		}
	}
	var ready []marshal.Task
	for _, i := range order {
		t := run.Tasks[i]
		if t.State != marshal.Queued && t.State != marshal.Returned && t.State != marshal.Reassigned {
			continue
		}
		if !marshalDepsMerged(run, t) {
			continue
		}
		if waiting, err := s.privateProcess05WaitPending(ctx, run, t); err != nil {
			return nil, err
		} else if waiting {
			continue
		}
		ready = append(ready, t)
	}
	// Select the batch before launching any worker.
	var candidates []marshal.Task
	var reserved []MarshalDispatch
	for _, t := range ready {
		if t.State != marshal.Queued && t.State != marshal.Returned && t.State != marshal.Reassigned {
			continue
		}
		if !marshalDepsMerged(run, t) || (s.HeldTask != nil && s.HeldTask(runID, t.PlanTaskID)) {
			continue
		}
		can, stop := canLaunchCandidate(run, t, reserved)
		if stop {
			break
		}
		if !can {
			continue
		}
		candidates = append(candidates, t)
		reserved = append(reserved, MarshalDispatch{TaskID: t.PlanTaskID})
		if shouldStopAfterLaunch(run, t) {
			break
		}
	}
	// A launch held by a provider's recovery pace goes to the end of the
	// round with its retry time; on its next turn the round waits for that
	// time, then rechecks everything below before it launches. The round
	// keeps one wait at a time: the earliest held launch comes first.
	waitUntil := map[string]time.Time{}
	var held []DispatchAdmission
	defer func() { s.noteAdmissionHold(runID, held) }()
	for idx := 0; idx < len(candidates); idx++ {
		t := candidates[idx]
		admitAt := waitUntil[t.PlanTaskID]
		if !admitAt.IsZero() {
			if err := s.waitAdmission(ctx, admitAt); err != nil {
				return launched, err
			}
		}
		if err := s.runCommandSafePoint(ctx, runID); err != nil {
			return launched, err
		}
		if fresh, _, err := s.load(ctx, runID); err != nil {
			return launched, err
		} else if !slices.Equal(run.Commands, fresh.Commands) || fresh.State == marshal.Closed ||
			slices.ContainsFunc(fresh.Tasks, func(task marshal.Task) bool { return task.OwnerDropped }) {
			// Keep the reserved round's admission snapshot unless an operator
			// command changed it. Dispatch itself updates persisted task states.
			run = fresh
		}
		if run.CommandFence != "" || run.State == marshal.AwaitingUser || run.State == marshal.Closed {
			break
		}
		if i := taskIndex(run, t.PlanTaskID); i >= 0 {
			t = run.Tasks[i]
		}
		canLaunch, stop := canLaunchCandidate(run, t, launched)
		if stop {
			break
		}
		if !canLaunch {
			continue
		}
		if t.State != marshal.Queued && t.State != marshal.Returned && t.State != marshal.Reassigned {
			continue
		}
		// The owner's mid-run change holds this task: skip it so it does not
		// launch until the hold is released. A task already running is past
		// this point and is never held.
		if s.HeldTask != nil && s.HeldTask(runID, t.PlanTaskID) {
			continue
		}
		if !marshalDepsMerged(run, t) {
			continue
		}
		if waiting, err := s.privateProcess05WaitPending(ctx, run, t); err != nil {
			return launched, err
		} else if waiting {
			continue
		}
		// Only a worker that used up its returns is moved on here; a task
		// the operator already moved (its new worker has none) keeps it.
		if t.State == marshal.Reassigned && len(t.ReturnsByAgent) <= 1 && t.ReturnsByAgent[t.Worker] > 0 && !isProviderFailover(t) {
			// A worker the owner gave the task is not replaced here either:
			// the task stops for the owner with what he can do.
			if ownerChoseWorker(t) {
				reason := fmt.Sprintf("task %s used its returns on %s, the provider you gave it, and MARSHAL did not move it; use /marshal retry %s or /marshal reassign %s <provider>", t.PlanTaskID, providerHealthKey(t.Worker), t.PlanTaskID, t.PlanTaskID)
				return launched, errors.Join(errors.New(reason), s.Escalate(ctx, runID, t.PlanTaskID, marshal.CodeNoReassignWorker, reason))
			}
			next := s.otherWorkerFor(ctx, run.Settings, t.Worker, t.Mode)
			if next == "" {
				reason := fmt.Sprintf("no other worker supports %s mode for reassignment; operator intervention required", t.Mode)
				return launched, errors.Join(errors.New(reason), s.Escalate(ctx, runID, t.PlanTaskID, marshal.CodeNoReassignWorker, reason))
			}
			if err := s.Reassign(ctx, runID, t.PlanTaskID, next); err != nil {
				return launched, err
			}
			t.Worker = next
			if i := taskIndex(run, t.PlanTaskID); i >= 0 {
				run.Tasks[i].Worker = next
			}
			canLaunch, stop = canLaunchCandidate(run, t, launched)
			if stop {
				break
			}
			if !canLaunch {
				continue
			}
		}
		admissionPolicy := s.projectSettingsSnapshot(ctx, run.Settings)
		// Bound builders verify all candidates together in dispatch, before
		// the final gate. A failed first choice must still allow failover.
		if !s.roleDispatch(run, t) && s.InstalledVersion != nil && admissionPolicy.ProviderEnabled(t.Worker) {
			// The provider is checked by itself the first time a plan routes
			// work to it (one model call, one Activity line), before the
			// governance verdict below could stop an unchecked one. A failed
			// check stops this task only; the round goes on with the others.
			// The check keeps to the limits dispatch admission keeps to, and
			// to the owner's switch: a provider that admission would refuse
			// for a limit, or that is switched off, is not called.
			if err := s.checkProviderFirstUse(ctx, runID, run, t, true); err != nil {
				if taskStoppedByProviderCheck(err) {
					continue
				}
				return launched, err
			}
			if g := s.workerTaskGovernance(ctx, t); !g.Governed() {
				if reason := s.providerLimitReason(ctx, run, t, s.clock()); reason != "" && s.ProbeWorker != nil && (g.State == constitution.GovernanceUnverified || g.State == constitution.GovernanceDegraded) {
					// The provider has no current check and admission would
					// refuse it for a limit, so it was not called: this task
					// waits for the limit to lift and is checked then. Only
					// it stops.
					waiting := &ProviderNotCheckedError{Provider: providerHealthKey(t.Worker), AtLimit: reason}
					if pauseErr := s.pauseTaskProviderCheck(ctx, runID, t.PlanTaskID, waiting); pauseErr != nil {
						return launched, errors.Join(waiting, pauseErr)
					}
					continue
				}
				return launched, s.Escalate(ctx, runID, t.PlanTaskID, marshal.CodeWorkerNotGoverned, fmt.Sprintf("worker %s is not governed (%s): %s", t.Worker, g.State, strings.Join(g.Reasons, " ")))
			}
		}
		// The hold may have landed since the check above: claim the
		// launch under the hold's own lock so the two cannot cross.
		end := func() {}
		if s.ClaimDispatch != nil {
			claimEnd, ok := s.ClaimDispatch(runID, t.PlanTaskID)
			if !ok {
				continue
			}
			if claimEnd != nil {
				end = claimEnd
			}
		}
		d, err := s.dispatchWithBrief(ctx, runID, t.PlanTaskID, "", brief)
		end()
		if err != nil {
			var unchecked *ProviderNotCheckedError
			if errors.As(err, &unchecked) {
				// A provider that is not checked (a check that failed here,
				// one that could not run, or the provider a reassignment
				// moved the task to) stops this task only.
				if !unchecked.TaskPaused {
					if pauseErr := s.pauseTaskProviderCheck(ctx, runID, t.PlanTaskID, unchecked); pauseErr != nil {
						return launched, errors.Join(err, pauseErr)
					}
				}
				continue
			}
			var blocked *DispatchAdmissionError
			if !errors.As(err, &blocked) {
				return launched, err
			}
			adm := blocked.Admission
			if refilling, _ := ctx.Value(rollingRefillKey{}).(bool); refilling && adm.RetryAt != nil {
				// The next round waits for the pace; refill does not.
				continue
			}
			if adm.RetryAt != nil && adm.RetryAt.After(admitAt) {
				if admitAt.IsZero() && s.RecordActivity != nil {
					s.RecordActivity(firstNonEmpty(strings.TrimSpace(t.Title), t.PlanTaskID) + " is waiting: " + adm.Reason + ".")
				}
				waitUntil[t.PlanTaskID] = *adm.RetryAt
				candidates = append(candidates, t)
				continue
			}
			held = append(held, adm)
			continue
		}
		launched = append(launched, d)
		s.markDispatchLive(runID, []MarshalDispatch{d})
		if shouldStopAfterLaunch(run, t) {
			break
		}
	}
	return launched, nil
}

// pauseHolds reports whether the person's pause (or change) holds any task
// of run.
func (s *MarshalService) pauseHolds(runID string, run marshal.Run) bool {
	if s.HeldTask == nil {
		return false
	}
	for _, t := range run.Tasks {
		if !t.OwnerDropped && s.HeldTask(runID, t.PlanTaskID) {
			return true
		}
	}
	return false
}

// waitPausedExecution blocks, before the final check, while the person's
// pause holds the run and part of its canonical execution is paused, until
// the hold changes or ctx ends. Checking the run then would only find a
// paused part and stop on it; the run waits as paused instead. It reports
// whether it waited.
func (s *MarshalService) waitPausedExecution(ctx context.Context, runID string, run marshal.Run) (bool, error) {
	if s.HoldChanged == nil || s.process05Paused == nil {
		return false, nil
	}
	changed := s.HoldChanged()
	if !s.pauseHolds(runID, run) || !s.process05Paused(ctx, run) {
		return false, nil
	}
	return s.waitRunChange(ctx, runID, changed)
}

// settleFinishedExecution ends each part of the run's canonical execution
// whose work finished while it was paused (Runtime.settleProcess05), right
// before the final check, which needs every part ended. Execute reaches it
// only once the person's pause no longer holds the run
// (waitPausedExecution); the person's own close may reach it during a hold.
func (s *MarshalService) settleFinishedExecution(ctx context.Context, run marshal.Run) error {
	if s.process05Settle == nil {
		return nil
	}
	return s.process05Settle(ctx, run)
}

// waitHeldTasks blocks while nothing else can move and a held task that has
// not started would otherwise be ready (its dependencies are merged), until
// the held set changes or ctx ends: only the hold stops the run, so it waits
// rather than ends. A run stuck for any other reason still reports it. It
// reports whether it waited, so Execute takes another round with the new
// hold. changed is the change channel from before the round chose its tasks:
// a task released since then was passed by as held, so the round is taken
// again.
func (s *MarshalService) waitHeldTasks(ctx context.Context, runID string, run marshal.Run, changed <-chan struct{}) (bool, error) {
	if s.HeldTask == nil || changed == nil {
		return false, nil
	}
	held := false
	for _, t := range run.Tasks {
		if (t.State == marshal.Queued || t.State == marshal.Returned || t.State == marshal.Reassigned) && marshalDepsMerged(run, t) && s.HeldTask(runID, t.PlanTaskID) {
			held = true
			break
		}
	}
	if !held {
		select {
		case <-changed:
			return true, ctx.Err()
		default:
			return false, nil
		}
	}
	return s.waitRunChange(ctx, runID, changed)
}

// finish verifies the integrated result and closes the run with the
// edition's required delivery authority.
func (s *MarshalService) finish(ctx context.Context, runID string, current func() (marshal.Run, error), observe MarshalObserver) (marshal.Run, error) {
	// A run that can deliver first checks that the delivery can
	// land: a retry while the checkout is still in the way does not verify
	// the same result again.
	if run, err := current(); err == nil && run.State == marshal.Verifying && (OwnerDeliveryRequired(run) || run.Settings.AcceptanceMode == marshal.AcceptMarshal && run.ValidCloseAuthorization()) {
		if project, err := s.Store.Project(ctx); err == nil && project.DefaultBranch != "" {
			if err := s.deliveryPrecheck(ctx, deliveryBranch(run, project), false); err != nil {
				var stop *DeliveryStopError
				if errors.As(err, &stop) {
					return run, err
				}
			}
		}
		// Wait before charging a verification turn. Close rechecks the exact
		// integrated commit and architecture before delivery.
		if s.defersArchitecture(ctx, run) {
			if head, exists, err := s.observeIntegrationHead(ctx, runID, run); err == nil && exists {
				if _, err := s.architectureDeliveryGateEdition(ctx, run, head); err != nil {
					return run, err
				}
			}
		}
		// The close verifies the integrated head. Auto uses this single pass
		// to prepare the owner's delivery decision.
		if OwnerDeliveryRequired(run) || run.Compatibility != nil && run.Compatibility.Disposition == "current" {
			return s.verifyAndClose(ctx, runID, run, current, observe)
		}
	}
	// Deferred architecture is bound when the owner or standing authority
	// attempts delivery. An integrated run remains available for Web review.
	if run, err := current(); err == nil && run.State == marshal.Verifying && deferArchitectureGate(run) {
		p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
		if err != nil {
			return run, err
		}
		if p.DefersArchitecture() {
			if run.Settings.AcceptanceMode == marshal.AcceptMarshal && run.ValidCloseAuthorization() {
				return s.verifyAndClose(ctx, runID, run, current, observe)
			}
			return run, nil
		}
	}
	if _, err := s.VerifyMerged(ctx, runID, unknownMarshalCharge()); err != nil {
		run, _ := current()
		return run, err
	}
	run, err := current()
	if err != nil || run.State != marshal.Verifying {
		return run, err
	}
	if run.Settings.AcceptanceMode == marshal.AcceptMarshal && run.ValidCloseAuthorization() {
		if err := s.retryAfterOwnerAccept(ctx, runID, observe, func() error { return s.Close(ctx, runID) }); err != nil {
			return run, err
		}
		return current()
	}
	return run, nil
}

// verifyAndClose records the usage of the final check and closes the run. A
// failed or unavailable check leaves a resumable pause.
func (s *MarshalService) verifyAndClose(ctx context.Context, runID string, run marshal.Run, current func() (marshal.Run, error), observe MarshalObserver) (marshal.Run, error) {
	if err := s.Charge(ctx, runID, "", "verification", unknownMarshalCharge()); err != nil {
		err = s.pauseVerificationFailure(ctx, runID, err)
		after, _ := current()
		return after, err
	}
	head, err := gitMarshal(ctx, filepath.Join(s.Worktrees, integrationTaskID(runID, run)), "rev-parse", "HEAD")
	if err != nil {
		err = s.pauseVerificationFailure(ctx, runID, err)
		after, _ := current()
		return after, err
	}
	s.codeEvidenceVerify(ctx, runID, run, head)
	err = s.retryAfterOwnerAccept(ctx, runID, observe, func() error { return s.closeRun(ctx, runID, observe, OwnerDeliveryRequired(run)) })
	var stage *closeVerificationError
	if errors.As(err, &stage) {
		if stage.result != "" {
			paused, rev, loadErr := s.load(ctx, runID)
			if loadErr != nil {
				return paused, loadErr
			}
			if paused.State == marshal.Verifying {
				pause := refusedIntegration(paused, head, stage.session, stage.result)
				pauseMarshal(&paused, pause)
				if loadErr = s.save(ctx, runID, paused, rev); loadErr != nil {
					return paused, loadErr
				}
			}
			return current()
		}
		err = s.pauseVerificationFailure(ctx, runID, stage.err)
	}
	after, currentErr := current()
	if err != nil {
		return after, err
	}
	return after, currentErr
}

func marshalDepsMerged(run marshal.Run, t marshal.Task) bool {
	_, blocked := unmergedDependencyAdmission(run, t)
	return !blocked
}

// projectSettingsSnapshot reads the saved project settings snapshot for
// admission-time provider eligibility and failover policy, falling back to
// the run's snapshot when no project settings record has been written yet.
func (s *MarshalService) projectSettingsSnapshot(ctx context.Context, fallback marshal.Settings) marshal.Settings {
	if s == nil || s.Store == nil || s.ProjectID == "" {
		return fallback
	}
	rec, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil || rec.Revision == 0 {
		return fallback
	}
	return rec.Value
}

// otherWorkerFor picks an eligible configured worker other than current using
// the project settings snapshot for provider enablement and failover order.
func (s *MarshalService) otherWorkerFor(ctx context.Context, fallback marshal.Settings, current string, mode marshal.WorkerMode) string {
	drivers := s.Drivers
	if mode == marshal.Governed && s.GovernedDrivers != nil {
		drivers = s.GovernedDrivers
	}
	policy := s.projectSettingsSnapshot(ctx, fallback)
	names := make([]string, 0, len(drivers))
	for name, d := range drivers {
		if marshalHarnessName(name) != marshalHarnessName(current) && d != nil && d.Mode() == mode && policy.ProviderEnabled(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	names = orderReassignCandidates(policy, names)
	if len(names) == 0 {
		return ""
	}
	// Prefer a worker whose harness is currently verified: an unverified one
	// (no profile, or no explicit model) fails its probe at dispatch and
	// leaves the reassigned task stalled.
	if s.Store != nil {
		for _, name := range names {
			if s.workerGovernance(ctx, name).Governed() {
				return name
			}
		}
	}
	return names[0]
}

// marshalMaxRounds bounds Execute's loop by the work a run can legitimately
// need: every task dispatched, reviewed and merged across all its allowed
// returns and one reassignment, plus verification. Infrastructure attempts
// extend the allowance only as failures are recorded, including unlimited retries.
func marshalMaxRounds(run marshal.Run) int {
	limit := run.Settings.ReworkLimit
	if limit < 1 {
		limit = 1
	}
	return len(run.Tasks)*(limit+2)*3 + 10 + infraRetryRounds(run)
}

// unknownMarshalCharge is usage the runtime could not measure.
func unknownMarshalCharge() marshal.Charge {
	return marshal.Charge{Tokens: marshal.Amount{Known: false}, Money: marshal.Amount{Known: false}}
}

// stalledRunDetail is the raw cause of a stall: how many rounds ran and the
// state of every task that had not finished, for the log and the paused
// card's raw error.
func stalledRunDetail(run marshal.Run, rounds int) string {
	var open []string
	for _, t := range run.Tasks {
		if t.State != marshal.Merged && t.State != marshal.Cancelled {
			open = append(open, t.PlanTaskID+" "+string(t.State))
		}
	}
	return fmt.Sprintf("%d rounds without progress; unfinished tasks: %s", rounds, strings.Join(open, ", "))
}
