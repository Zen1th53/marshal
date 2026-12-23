package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
)

const laneAdmissionEscalation = "task lane admission refused"

func admissionMismatch(field string, expected, found any) error {
	format := func(value any) string {
		switch value.(type) {
		case string, []string:
			return fmt.Sprintf("%q", value)
		default:
			return fmt.Sprint(value)
		}
	}
	return fmt.Errorf("%w: %s: expected %s, found %s", ErrProcess05Admission, field, format(expected), format(found))
}

func redactLaneAdmissionDetail(detail string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f:
			return -1
		default:
			return r
		}
	}, redaction.Diagnostic(detail)))
}

func firstNonEmpty(first, fallback string) string {
	if first != "" {
		return first
	}
	return fallback
}

// isTaskLaneAdmissionRefusal reports a dispatch the execution engine refused
// while opening the task's lane, before any worker ran. The error may arrive
// wrapped or as text through a driver, so the sentinel text is matched too.
func isTaskLaneAdmissionRefusal(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrProcess05Admission) {
		return true
	}
	text := err.Error()
	for _, refusal := range []string{
		"process 05: invalid Marshal task branch",
		ErrProcess05Admission.Error(),
	} {
		if strings.Contains(text, refusal) {
			return true
		}
	}
	if !strings.Contains(text, "task lane") {
		return false
	}
	for _, kind := range []error{execution.ErrRunBlocked, execution.ErrRunConflict, execution.ErrRunInvalid, execution.ErrLeaseConflict} {
		if errors.Is(err, kind) || strings.Contains(text, kind.Error()) {
			return true
		}
	}
	return false
}

// laneRefusalRetrySafe reports whether a lane refusal may go away by
// itself: the engine blocked the lane (too many tasks running, or an earlier
// attempt still holding it), as opposed to a workspace that does not match
// the approved plan, which a retry cannot change.
func laneRefusalRetrySafe(err error) bool {
	return errors.Is(err, execution.ErrRunBlocked) || strings.Contains(err.Error(), execution.ErrRunBlocked.Error())
}

// orphanLaneRefusal marks the engine's refusal of an attempt whose lane is
// still recorded as running with no executor: a restart interrupted it.
const orphanLaneRefusal = "orphan task lane requires explicit reconciliation"

// isOrphanLaneRefusal reports a lane refusal caused by an interrupted
// earlier attempt of the task (Marshal was stopped while its worker ran).
func isOrphanLaneRefusal(err error) bool {
	return err != nil && strings.Contains(err.Error(), orphanLaneRefusal)
}

// laneAdmissionRetried holds the tasks whose lane refusal Marshal already
// retried by itself, keyed by repository, run and plan task, so it retries
// once and then pauses. An operator retry clears the entry (RetryTask).
var laneAdmissionRetried sync.Map

func (s *MarshalService) laneAdmissionKey(runID, taskID string) string {
	return s.Repository + "\x00" + runID + "\x00" + taskID
}

// forgetLaneAdmissionRetry lets the next refusal of the task be retried by
// itself once more, after the operator retried it.
func (s *MarshalService) forgetLaneAdmissionRetry(runID, taskID string) {
	laneAdmissionRetried.Delete(s.laneAdmissionKey(runID, taskID))
}

// escalateTaskLaneAdmission stops a task whose lane could not be opened. No
// worker ran, so it is not a return and spends no rework; a refusal that
// repeats on every attempt therefore cannot exhaust the rework limit.
//
// A retry-safe refusal is first retried once by itself, as the operator's
// Enter would (RetryTask): the task goes back to be dispatched, nothing is
// counted against it, and Activity says so. If it is refused again, or the
// refusal cannot go away by itself, the task is escalated once and the run
// pauses until the operator retries it.
func (s *MarshalService) escalateTaskLaneAdmission(ctx context.Context, runID string, run marshal.Run, rev int64, i int, cause error) error {
	detail := cause.Error()
	for _, prefix := range []error{ErrProcess05Admission, execution.ErrRunConflict, execution.ErrRunInvalid, execution.ErrRunBlocked, execution.ErrLeaseConflict} {
		detail = strings.TrimPrefix(detail, prefix.Error()+": ")
	}
	detail = redactLaneAdmissionDetail(detail)
	machine := boundedRedacted(laneAdmissionEscalation+": "+detail, runNoticeDetailLimit)
	t := run.Tasks[i]
	taskID := t.PlanTaskID
	orphan := isOrphanLaneRefusal(cause)
	if orphan && s.process05CloseOrphanLane != nil {
		// A restart interrupted the task's attempt. Marshal closes that
		// attempt (it keeps its work and evidence) and starts the task
		// again in a fresh lane; nothing is counted against the task.
		how := s.stoppedAttemptOf(ctx, run, t)
		closeErr := s.process05CloseOrphanLane(ctx, run, t)
		if closeErr == nil {
			// As after a stop (restartStoppedTask), an attempt the owner
			// stopped, or whose worker never started, uses up no automatic
			// retry. One that was cut off at work does: that is what ends
			// the restarts of a task that takes Marshal down each time.
			run.Tasks[i].OwnerRetryCredit = run.Tasks[i].OwnerRetryCredit || how == attemptWorkerEnded || how == attemptCutOff || how == attemptCrashed
			return s.restartInterruptedLaneTask(ctx, runID, run, rev, i, machine, countCutOffStart(&run.Tasks[i], how))
		}
		detail += ". Closing the interrupted attempt failed: " + redactLaneAdmissionDetail(closeErr.Error())
	}
	if laneRefusalRetrySafe(cause) && !orphan {
		if _, retried := laneAdmissionRetried.LoadOrStore(s.laneAdmissionKey(runID, taskID), true); !retried {
			return s.retryLaneAdmissionOnce(ctx, runID, run, rev, i, machine)
		}
	}
	run.Operation = nil
	if err := marshal.SetTaskState(&run.Tasks[i], marshal.Escalated); err != nil {
		return err
	}
	run.Tasks[i].EscalationReason = machine
	run.Tasks[i].EscalationCode = escalationCode(marshal.CodeLaneAdmission, machine)
	capacity := errors.Is(cause, execution.ErrRunBlocked) && strings.Contains(cause.Error(), "capacity exhausted")
	reason := taskID + " couldn't start because lane admission found a mismatch."
	summary := reason
	if capacity {
		reason = "A task couldn't start because too many tasks were running. Nothing ran."
		summary = firstNonEmpty(strings.TrimSpace(t.Title), taskID) + " couldn't start yet: too many tasks were running."
	} else if orphan {
		reason = "A task's earlier attempt was interrupted, and Marshal couldn't close it. Nothing new ran."
		summary = firstNonEmpty(strings.TrimSpace(t.Title), taskID) + " couldn't start: its earlier attempt was interrupted and is still recorded as running."
	}
	action := marshal.PauseRetryTask
	next := "Press Enter to try it again."
	if taskID == run.FinalFixTask && run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto && !laneRefusalRetrySafe(cause) {
		// Retrying the same sealed plan cannot repair a binding mismatch.
		// Use the Board's amendment flow, which keeps the merged results.
		action = marshal.PauseUsePlan
		reason = taskID + " could not start because its execution lane does not match the approved plan."
		next = "Ask Marshal to amend the plan for " + taskID + " with a valid worker and task scope, then approve the amended plan."
		summary = reason + " " + next
	}
	pauseMarshal(&run, marshal.Pause{Reason: reason, Resolutions: []string{next}, Detail: detail, Code: marshal.CodeLaneAdmission, Action: action, TaskID: taskID})
	event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalEscalated, map[string]any{
		"reason": machine, "summary": summary, "counted": false,
	})
	if err != nil {
		return err
	}
	return s.saveWithDecision(ctx, runID, run, rev, &event)
}

// countCutOffStart counts a start that the end of Marshal itself cut off before
// the worker ran, and reports whether the task has to wait for the owner now:
// a task whose very start takes Marshal down would otherwise be started again
// after every restart, without end.
func countCutOffStart(t *marshal.Task, how stoppedAttempt) bool {
	if how != attemptCrashed && how != attemptCrashedGoesOn {
		t.CutOffStarts = 0
		return false
	}
	t.CutOffStarts++
	return t.CutOffStarts >= marshal.CutOffStartLimit
}

// waitAfterCutOffStarts pauses the run for the owner, whose Continue starts the
// task again, and the count begins anew.
func waitAfterCutOffStarts(run *marshal.Run, i int) (summary string) {
	t := &run.Tasks[i]
	t.CutOffStarts = 0
	pause := safetyPause(marshal.CodeRetriesUsed, t.PlanTaskID, "", marshal.Reviewing)
	pause.Reason = pause.CutOffStartReason()
	pauseMarshal(run, pause)
	return pause.Reason
}

// restartInterruptedLaneTask sends a task whose interrupted attempt Marshal
// just closed back to be dispatched in its next lane. No worker of this
// attempt handed anything in, so nothing is counted against the task; the
// closed attempt keeps its lane, worktree and evidence.
func (s *MarshalService) restartInterruptedLaneTask(ctx context.Context, runID string, run marshal.Run, rev int64, i int, machine string, wait bool) error {
	t := &run.Tasks[i]
	run.Operation = nil
	retireInterruptedLane(t)
	if err := marshal.SetTaskState(t, marshal.Returned); err != nil {
		return err
	}
	run.State = marshal.Reviewing
	summary := firstNonEmpty(strings.TrimSpace(t.Title), t.PlanTaskID) + ": its earlier attempt was interrupted; Marshal closed it and will start the task again."
	if wait {
		summary = waitAfterCutOffStarts(&run, i)
	}
	if err := s.save(ctx, runID, run, rev); err != nil {
		return err
	}
	s.forgetLaneAdmissionRetry(runID, t.PlanTaskID)
	if s.RecordActivity != nil {
		s.RecordActivity(summary)
	}
	return s.record(ctx, runID, t.PlanTaskID, events.EventTypeMarshalTaskReturned, map[string]any{"reason": machine, "summary": summary, "counted": false, "retry": !wait, "interrupted_lane_closed": true})
}

// stoppedAttempt says how the current attempt of a task ended when the run
// stopped before Marshal took over a result from it.
type stoppedAttempt int

const (
	attemptNotStopped    stoppedAttempt = iota
	attemptWorkerEnded                  // the owner stopped its worker
	attemptCutOff                       // the owner's stop cut it off before its worker started
	attemptCrashed                      // Marshal ended before its worker started
	attemptResultLost                   // its worker finished, but nobody took the result over
	attemptGoesOn                       // nothing ended: the same attempt goes on
	attemptCrashedGoesOn                // Marshal ended before its worker started; the same attempt goes on
)

// stoppedAttemptOf reports whether the task's current attempt ended because
// the run stopped, not because its worker failed. In Manual a stopped build
// has its own Continue, which works on in the same attempt's order.
func (s *MarshalService) stoppedAttemptOf(ctx context.Context, run marshal.Run, task marshal.Task) stoppedAttempt {
	if s.runtime == nil || !run.Process05Bound || task.Mode != marshal.Governed || run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return attemptNotStopped
	}
	parts, err := s.runtime.process05Runs(ctx, run)
	if err != nil {
		return attemptNotStopped
	}
	lanes := reworkFailedLaneWorker(run, task)
	id := ""
	if len(parts) > 0 {
		id = taskExecutionID(parts[0], run, task)
	}
	if id == "" {
		if lanes {
			return attemptGoesOn // its lane never opened
		}
		return attemptNotStopped
	}
	engine := s.runtime.Execution().Engine()
	if stopped, err := engine.OwnerStoppedTask(ctx, id, task.PlanTaskID); err == nil && stopped {
		return attemptWorkerEnded
	}
	idle, err := engine.IdleTaskAttempt(ctx, id, task.PlanTaskID)
	if err != nil {
		return attemptNotStopped
	}
	switch idle {
	case execution.IdleAttemptReady:
		return attemptGoesOn
	case execution.IdleAttemptReadyCrashed:
		return attemptCrashedGoesOn
	case execution.IdleAttemptCutOff:
		return attemptCutOff
	case execution.IdleAttemptCrashed:
		return attemptCrashed
	case execution.IdleAttemptCompleted:
		// A finished lane is closed to a second hand-in, so the task is
		// built again.
		if lanes {
			return attemptResultLost
		}
	}
	return attemptNotStopped
}

// ownerStopped reports whether the owner's Stop, not a failure, ended the
// worker of an Auto task. Either the run or its execution records the stop
// first. In Manual a stopped build has its own Continue.
func (s *MarshalService) ownerStopped(ctx context.Context, run marshal.Run, task marshal.Task) bool {
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return false
	}
	return run.Pause != nil && strings.HasPrefix(run.Pause.Reason, "operator requested stop") ||
		s.stoppedAttemptOf(ctx, run, task) == attemptWorkerEnded
}

// restartStoppedTask sends a task whose attempt the stop ended back to be
// dispatched, once the run continues. That is no failure and no rework, and
// starting again uses up no automatic retry. The stopped attempt keeps its
// worktree. An attempt that can go on is only queued again, as a task parked
// by a pause is (parkPausedTask).
func (s *MarshalService) restartStoppedTask(ctx context.Context, runID string, run marshal.Run, rev int64, i int, how stoppedAttempt) error {
	t := &run.Tasks[i]
	if how == attemptGoesOn || how == attemptCrashedGoesOn {
		if err := marshal.SetTaskState(t, marshal.Queued); err != nil {
			return err
		}
		waits := ""
		if how == attemptCrashedGoesOn && countCutOffStart(t, how) {
			waits = waitAfterCutOffStarts(&run, i)
		}
		if err := s.save(ctx, runID, run, rev); err != nil {
			return err
		}
		if waits != "" && s.RecordActivity != nil {
			s.RecordActivity(waits)
		}
		return nil
	}
	run.Operation = nil
	if reworkFailedLaneWorker(run, *t) {
		retireInterruptedLane(t)
	} else {
		t.EvidenceAttemptBase++
	}
	if err := marshal.SetTaskState(t, marshal.Returned); err != nil {
		return err
	}
	t.OwnerRetryCredit = true
	t.LaunchKey = ""
	reviewUnlessPaused(&run)
	var reason, summary string
	switch how {
	case attemptWorkerEnded:
		reason, summary = "the owner stopped the worker", "You stopped this task's worker; Marshal starts the task again in a fresh session. The stopped attempt keeps its worktree."
	case attemptResultLost:
		reason, summary = "the run stopped before the result was taken over", "The run stopped before Marshal took over this task's result; Marshal builds the task again. The earlier result keeps its worktree."
	default:
		reason, summary = "the run stopped before the worker started", "The run stopped before this task's worker started; Marshal starts it now."
	}
	summary = firstNonEmpty(strings.TrimSpace(t.Title), t.PlanTaskID) + ": " + summary
	wait := countCutOffStart(t, how)
	if wait {
		summary = waitAfterCutOffStarts(&run, i)
	}
	event, err := s.decisionEvent(runID, t.PlanTaskID, events.EventTypeMarshalTaskReturned, map[string]any{
		"reason": reason, "summary": summary, "counted": false, "retry": !wait, "fresh_session": true, "owner_stop": how == attemptWorkerEnded,
	})
	if err != nil {
		return err
	}
	if err := s.saveWithDecision(ctx, runID, run, rev, &event); err != nil {
		return err
	}
	s.forgetLaneAdmissionRetry(runID, t.PlanTaskID)
	if s.RecordActivity != nil {
		s.RecordActivity(summary)
	}
	return nil
}

// retryLaneAdmissionOnce sends a task whose lane was refused back to be
// dispatched again, once, without counting it: no worker ran.
func (s *MarshalService) retryLaneAdmissionOnce(ctx context.Context, runID string, run marshal.Run, rev int64, i int, machine string) error {
	t := &run.Tasks[i]
	run.Operation = nil
	if err := marshal.SetTaskState(t, marshal.Returned); err != nil {
		return err
	}
	run.State = marshal.Reviewing
	summary := firstNonEmpty(strings.TrimSpace(t.Title), t.PlanTaskID) + " couldn't start yet; Marshal is trying it once more."
	if err := s.save(ctx, runID, run, rev); err != nil {
		return err
	}
	if s.RecordActivity != nil {
		s.RecordActivity(summary)
	}
	return s.record(ctx, runID, t.PlanTaskID, events.EventTypeMarshalTaskReturned, map[string]any{"reason": machine, "summary": summary, "counted": false, "retry": true, "lane_admission_retry": true})
}

// admissionHolds keeps, per repository and run, the last launch the
// dispatcher held this round without a time to retry, so a run that cannot
// move says why instead of a generic stop.
var admissionHolds sync.Map

func (s *MarshalService) noteAdmissionHold(runID string, held []DispatchAdmission) {
	key := s.Repository + "\x00" + runID
	if len(held) == 0 {
		admissionHolds.Delete(key)
		return
	}
	admissionHolds.Store(key, held[0])
}

func (s *MarshalService) admissionHold(runID string) (DispatchAdmission, bool) {
	v, ok := admissionHolds.Load(s.Repository + "\x00" + runID)
	if !ok {
		return DispatchAdmission{}, false
	}
	return v.(DispatchAdmission), true
}

// AdmissionHold is the launch the dispatcher last held for runID without a
// time to retry, for the Board to say why the run waits.
func (s *MarshalService) AdmissionHold(runID string) (DispatchAdmission, bool) {
	if s == nil {
		return DispatchAdmission{}, false
	}
	return s.admissionHold(runID)
}

// waitAdmission blocks until until, when a held launch may be admitted.
func (s *MarshalService) waitAdmission(ctx context.Context, until time.Time) error {
	if s.admissionWait != nil {
		return s.admissionWait(ctx, until)
	}
	d := until.Sub(s.clock())
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// AdmissionHoldError is a run that cannot move because admission holds its
// remaining tasks; Admission says which and why.
type AdmissionHoldError struct {
	RunID     string
	Admission DispatchAdmission
}

func (e *AdmissionHoldError) Error() string {
	return "marshal run " + e.RunID + " cannot progress: " + e.Admission.Reason
}

// StopReason is the stop as the Board shows it.
func (e *AdmissionHoldError) StopReason() (string, string) {
	task := firstNonEmpty(e.Admission.TaskID, "A task")
	switch e.Admission.Code {
	case AdmissionQuotaUnknown:
		return task + " is waiting: " + e.Admission.Provider + "'s usage limit can't be read after its reset, so nothing new starts on it.", "Refresh the provider's usage, or approve a plan change that moves the task, then press Enter."
	case AdmissionCapacity:
		return task + " is waiting: every lane new work may use is taken.", "Answer the waiting approvals or wait for the host lane cap to lift, then press Enter."
	}
	return task + " is waiting: " + e.Admission.Reason + ".", "Press Enter to try again."
}
