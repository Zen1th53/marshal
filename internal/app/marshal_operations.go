package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/verification"
)

// ErrUnfinishedLifecycleOperation reports that a journaled lifecycle
// operation is still active or interrupted and must be reconciled before
// starting another lifecycle change.
var ErrUnfinishedLifecycleOperation = errors.New("unfinished lifecycle operation")

func (s *MarshalService) beginOperation(ctx context.Context, runID string, run marshal.Run, rev int64, op *marshal.LifecycleOperation) (int64, error) {
	return s.beginOperationWith(ctx, runID, run, rev, op, nil)
}

// beginOperationWith journals op in the same save as the decision that leads
// to it, when there is one.
func (s *MarshalService) beginOperationWith(ctx context.Context, runID string, run marshal.Run, rev int64, op *marshal.LifecycleOperation, decision *events.Event) (int64, error) {
	if run.Operation != nil {
		return rev, unfinishedOperationRefusal(runID, run.Operation)
	}
	if _, reserved := op.Event.Data["event_artifact"]; reserved {
		return rev, fmt.Errorf("%w: reserved event_artifact key in inline intent", errMarshalEventArtifact)
	}
	id, err := model.NewID("marshal-op-")
	if err != nil {
		return rev, err
	}
	op.ID = id
	op.Event.ID = id
	op.Event.Subject = s.ProjectID
	op.Event.RunID = runID
	op.Event.TaskID = op.TaskID
	op.Event.At = s.clock()
	if op.Event.Data == nil {
		op.Event.Data = map[string]any{}
	}
	op.Event.Data["operation_id"] = id
	op.Event.Data["operation_kind"] = op.Kind
	if id, _ := ctx.Value(activeManualAttemptKey{}).(string); id != "" {
		op.Event.Data["manual_request_id"] = id
	}
	if model, ok := s.Model.(interface{ MarshalConversationID() string }); ok && model.MarshalConversationID() != "" {
		op.Event.Data["model_session_id"] = model.MarshalConversationID()
	}
	if err := s.boundMarshalEvent(&op.Event); err != nil {
		return rev, err
	}
	run.Operation = op
	if err = s.saveWithDecision(ctx, runID, run, rev, decision); err != nil {
		return rev, err
	}
	if op.Kind == "launch" {
		s.runtime.forgetWorkerResult(runID, op.TaskID)
	}
	return rev + 1, nil
}

func (s *MarshalService) completeOperation(ctx context.Context, runID string, rev int64, op *marshal.LifecycleOperation) error {
	if op.Next == nil {
		return errors.New("lifecycle completion snapshot is missing")
	}
	// Artifact creation and verification must finish before the external effect.
	// Completion only checks the bounded event that will enter the transaction.
	if err := op.Event.Validate(); err != nil {
		return err
	}
	next := *op.Next
	next.Operation = nil
	save := s.saveMarshalState
	if op.Kind == "hand-in" && op.Event.Data["recording_retry"] == true {
		save = s.saveCommandResult
		s.addSavedWordsToRetry(ctx, runID, op)
	}
	if err := save(ctx, runID, next, rev, &op.Event, op.HandIn, op.Attempt); err != nil {
		return err
	}
	if op.Kind == "hand-in" && op.HandIn != nil {
		s.runtime.bindWorkerResult(runID, op.TaskID, op.Attempt, *op.HandIn)
	}
	return s.atLifecycleBoundary(op.Kind, "receipt")
}
func (s *MarshalService) afterOperationEffect(op *marshal.LifecycleOperation) error {
	if s.AfterLifecycleEffect != nil {
		return s.AfterLifecycleEffect(op.Kind, op.ID)
	}
	return nil
}

// recoverOperation observes effects; it never launches a worker, merges, or
// advances a target again. Uncertain effects are retained for operator
// resolution rather than advertised as delivered. When the run is resumed, the
// saved result of a worker that had finished is handed in (collectSavedResults).
func (s *MarshalService) recoverOperation(ctx context.Context, runID string, run marshal.Run, rev int64) (marshal.Run, int64, error) {
	op := run.Operation
	if op == nil {
		return s.collectSavedResults(ctx, runID, run, rev)
	}
	s.announceSavedResults(ctx, runID, run)
	request, _ := ctx.Value(activeManualAttemptKey{}).(string)
	manualAttempt := request != "" || op.Event.Data["manual_request_id"] != nil
	if err := s.boundMarshalEvent(&op.Event); err != nil {
		return run, rev, fmt.Errorf("%w: %w", errMarshalEventArtifact, err)
	}
	op.Event.Data = copyMarshalEventData(op.Event.Data)
	completed := false
	unapplied := false
	switch op.Kind {
	case "launch":
		op.HandIn = nil
		op.Attempt = 0
		launchKey := ""
		if op.Next != nil {
			if i := taskIndex(*op.Next, op.TaskID); i >= 0 {
				launchKey = op.Next.Tasks[i].LaunchKey
			}
		}
		launchDisposition := driver.LaunchDisposition("")
		if s.LaunchSupervisor != nil && launchKey != "" && op.LaunchBase != nil && op.LaunchBase.ProcessStarted {
			var inspectErr error
			if launchDisposition, inspectErr = s.LaunchSupervisor.Inspect(launchKey); inspectErr != nil {
				launchDisposition = driver.LaunchAmbiguous
			}
			if launchDisposition == driver.LaunchAbsent {
				// The launch receipt proves no worker ran: treat it as an intent
				// that never reached the driver, keeping its key for the retry.
				op.LaunchBase.ProcessStarted = false
			}
		}
		if op.LaunchBase != nil && !op.LaunchBase.ProcessStarted {
			i := taskIndex(run, op.TaskID)
			if i < 0 {
				return run, rev, model.ErrNotFound
			}
			if launchDisposition == driver.LaunchAbsent {
				run.Tasks[i].LaunchKey = launchKey
			}
			if _, baseErr := s.admitLaunchBase(ctx, runID, run, run.Tasks[i], op.LaunchBase); baseErr != nil {
				if !errors.Is(baseErr, ErrStaleBase) {
					return run, rev, baseErr
				}
				// No process started, so the intent is safe to drop. Keep the
				// stale-base pause and evidence, and clear the operation so
				// amend and use-plan are not blocked by it.
				run.Operation = nil
				pauseMarshal(&run, staleBasePause(baseErr, op.TaskID))
				op.Event.Type = events.EventTypeMarshalEscalated
				op.Event.Data["launch_outcome"] = "interrupted before launch; stale base; intent cleared"
				op.Event.Data["reason"] = run.Pause.Reason
				op.Next = &run
				if err := s.boundMarshalEvent(&op.Event); err != nil {
					return run, rev, err
				}
				if err := s.completeOperation(ctx, runID, rev, op); err != nil {
					return run, rev, err
				}
				return run, rev + 1, baseErr
			}
			// No driver process started and the base/dependencies remain valid:
			// clear the saved intent so first execution validates fresh base
			// admission and prepares the worktree cleanly.
			run.Operation = nil
			op.Event.Type = events.EventTypeMarshalEscalated
			op.Event.Data["launch_outcome"] = "interrupted before launch; intent cleared"
			op.Event.Data["reason"] = "interrupted launch intent cleared before process start"
			op.Next = &run
			completed = true
			break
		}
		if op.LaunchBase != nil || run.BaseCommit != "" {
			checkRun := run
			if op.Next != nil && taskIndex(checkRun, op.TaskID) < 0 {
				checkRun = *op.Next
			}
			i := taskIndex(checkRun, op.TaskID)
			if i < 0 {
				return run, rev, model.ErrNotFound
			}
			if _, baseErr := s.admitLaunchBase(ctx, runID, checkRun, checkRun.Tasks[i], op.LaunchBase); baseErr != nil {
				if op.LaunchBase != nil && op.LaunchBase.RebuildWorkspace && op.Next != nil {
					if next := taskIndex(*op.Next, op.TaskID); next >= 0 {
						checkRun = *op.Next
						i = next
					}
				}
				dir := filepath.Join(s.Worktrees, taskArtifactID(runID, checkRun.Tasks[i]))
				if op.Dir != "" && op.Dir != dir {
					return run, rev, interruptedOperationRefusal(runID, op, marshal.EffectsUnknown, "unfinished launch names a different task worktree", []string{"/marshal status"})
				}
				return s.reconcileStartedStaleLaunch(ctx, runID, checkRun, rev, i, dir, baseErr)
			}
		}
		// A launch may have reached the driver even without a receipt. Treat it
		// as interrupted, never as queued work that Execute could launch again.
		if op.Next != nil {
			run = *op.Next
		}
		i := taskIndex(run, op.TaskID)
		if i < 0 {
			return run, rev, model.ErrNotFound
		}
		op.Event.Data["launch_outcome"] = "interrupted; driver completion unknown"
		if err := marshal.SetTaskState(&run.Tasks[i], marshal.Dispatched); err != nil {
			return run, rev, err
		}
		run.State = marshal.Dispatching
		// The started worker keeps the slot reserved for its launch.
		markSlotRunning(&run, launchKey)
		if j := run.SlotIndex(launchKey); j >= 0 && launchDisposition == driver.LaunchAmbiguous {
			run.Slots[j].State = marshal.SlotHeld
			run.Slots[j].Reason = "worker launch is ambiguous"
		}
		if launchDisposition == driver.LaunchAmbiguous {
			// The worker may still run: keep its slot and quarantine its output.
			op.Event.Data["launch_outcome"] = "interrupted; launch ambiguous; output quarantined"
			pauseMarshal(&run, marshal.Pause{Reason: "worker launch " + launchKey + " is ambiguous; its slot stays held and its output is quarantined", Resolutions: []string{"inspect the worker process and its worktree before resolving the held launch"}, Code: marshal.CodeOperationRecovery, Action: marshal.PauseResume, TaskID: op.TaskID})
		}
		op.Next = &run
		completed = true
	case "hand-in":
		completed = op.HandIn != nil && op.Next != nil
		if !completed && op.Event.Data["recording_retry"] == true {
			// Keep the recording pause. The kept branch may already contain
			// the commit, so a retry can still assemble it from the same checkout.
			if err := s.abandonOperationBecause(ctx, runID, op, "Recording the kept hand-in was interrupted"); err != nil {
				return run, rev, err
			}
			return s.load(ctx, runID)
		}
		if completed {
			// A paused run keeps the staged result and its reservation until
			// the person resumes it.
			if held, heldRev, err := s.quarantineStagedExit(ctx, runID, &run, rev, op); held || err != nil {
				return run, heldRev, err
			}
		}
		if completed {
			if err := s.repairRetainedHandInAttempt(ctx, runID, op); err != nil {
				return run, rev, err
			}
		}
		if !completed && s.interruptedResultSaved(ctx, runID, run, op) {
			// The worker's result is on disk: the task stays dispatched and the
			// next resume hands the work in.
			if err := s.abandonOperationBecause(ctx, runID, op, "Marshal stopped while it recorded the finished worker's result; the saved result is used when the run continues"); err != nil {
				return run, rev, err
			}
			reloaded, reloadedRev, err := s.load(ctx, runID)
			if err != nil {
				return run, rev, err
			}
			return s.collectSavedResults(ctx, runID, reloaded, reloadedRev)
		}
		if !completed {
			head, err := gitMarshal(ctx, op.Dir, "rev-parse", "HEAD")
			if err == nil {
				i := taskIndex(run, op.TaskID)
				if i >= 0 {
					run.Tasks[i].ResultCommit = head
					if err := marshal.SetTaskState(&run.Tasks[i], marshal.Escalated); err != nil {
						return run, rev, err
					}
				}
				op.Event.Data["result_commit"] = head
			}
		}
	case "merge":
		if op.Merge != nil && op.Merge.Candidate != "" {
			var holdErr error
			if completed, holdErr = s.recoverMergeIntent(ctx, runID, run, op, !manualAttempt && !op.Merge.OwnerChecked); holdErr != nil {
				return run, rev, holdErr
			}
			unapplied = (manualAttempt || op.Merge.OwnerChecked) && !completed
			break
		}
		ref := op.Target
		if ref == "" {
			ref = "refs/heads/" + integrationBranch(runID, run)
		}
		head, err := gitMarshal(ctx, s.Repository, "rev-parse", "--verify", ref)
		if err != nil {
			break
		} // No proven effect; retain artifacts and allow amendment.
		// The merge commit lands in the owner's history, so it names no
		// operation. Its proof is the integration ref holding a Marshal merge
		// of exactly the recorded before and accepted commits; merges made by
		// earlier versions, which also carried an operation line, match too.
		subject, err := gitMarshal(ctx, s.Repository, "log", "-1", "--format=%s", head)
		completed = err == nil && subject == "marshal: merge "+op.TaskID
		if completed {
			parents, err := gitMarshal(ctx, s.Repository, "rev-list", "--parents", "-n", "1", head)
			completed = err == nil && parents == head+" "+op.Before+" "+op.After
		}
		if !completed && head == op.Before {
			_, ancestorErr := gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", op.After, head)
			completed = ancestorErr == nil
		}
		if !completed && head != op.Before {
			return run, rev, interruptedOperationRefusal(runID, op, marshal.EffectsPartial, fmt.Sprintf("unfinished merge %s: integration moved; inspect retained worktree %s", op.ID, op.Dir), []string{"/marshal status", "/marshal amend"})
		}
		// A legacy merge is acknowledged only from a clean integration
		// checkout at the proven commit.
		if completed {
			if observed, _, obsErr := s.observeIntegrationHead(ctx, runID, run); obsErr != nil || observed != head {
				return run, rev, interruptedOperationRefusal(runID, op, marshal.EffectsPartial, fmt.Sprintf("unfinished merge %s: integration checkout does not match the merged commit; inspect retained worktree %s", op.ID, op.Dir), []string{"/marshal status", "/marshal amend"})
			}
		}
	case "close":
		repository, err := s.repositoryIdentity(ctx)
		if err != nil || (repository != run.Repository && !s.Store.DeliveryMoved(ctx, s.ProjectID, run.ApprovalScopeDigest, run.Repository, repository)) {
			return run, rev, interruptedOperationRefusal(runID, op, marshal.EffectsUnknown, "unfinished close: approved repository changed; inspect retained operation", []string{"/marshal status"})
		}
		head, err := gitMarshal(ctx, s.Repository, "rev-parse", op.Target)
		if err != nil {
			return run, rev, err
		}
		if op.DeliveryKind != "" {
			completed, unapplied, err = s.recoverChecksOnlyClose(ctx, runID, op, head)
			if err != nil {
				return run, rev, err
			}
		} else {
			completed = op.Authorized && head == op.After
			if completed {
				passed, fenceErr := s.hasChecksOnlyCloseFence(ctx, runID, op)
				if fenceErr != nil {
					return run, rev, fenceErr
				}
				if !passed && op.Before != op.After {
					return run, rev, fmt.Errorf("unfinished close %s: missing durable close fence proof; cannot prove fence passage; inspect %s and confirm the delivery before resolving the retained operation", op.ID, op.Target)
				}
				completed = passed
			}
			if !completed && head == op.Before {
				// The target never moved. The delivery had no effect at all
				// once its checkout is proved untouched as well.
				if err := s.closeTargetUntouched(ctx, op, standaloneManualRun(run)); err != nil {
					return run, rev, err
				}
				unapplied = true
			}
		}
		if completed {
			if err := s.verifyAppliedCloseCheckout(ctx, op, standaloneManualRun(run)); err != nil {
				return run, rev, err
			}
		}
		if !completed && !unapplied && head != op.Before {
			return run, rev, interruptedOperationRefusal(runID, op, marshal.EffectsPartial, fmt.Sprintf("unfinished close %s: target moved; inspect %s", op.ID, op.Target), []string{"/marshal status"})
		}
	default:
		return run, rev, fmt.Errorf("unknown lifecycle operation %s", op.Kind)
	}
	if completed {
		if err := s.boundMarshalEvent(&op.Event); err != nil {
			return run, rev, err
		}
		if err := s.completeOperation(ctx, runID, rev, op); err != nil {
			return run, rev, err
		}
		record, err := s.Store.GetMarshalRun(ctx, s.ProjectID, runID)
		if err == nil && op.Kind == "close" {
			_ = s.cleanupDeliveredRun(ctx, runID, record.Value, op.Target)
		}
		if err == nil && op.Kind == "launch" {
			return s.collectSavedResults(ctx, runID, record.Value, record.Revision)
		}
		return record.Value, record.Revision, err
	}
	if unapplied && (manualAttempt || op.Kind == "close" && standaloneManualRun(run)) {
		if err := s.abandonOperationBecause(ctx, runID, op, "Manual attempt interrupted before the branch moved"); err != nil {
			return run, rev, err
		}
		return s.load(ctx, runID)
	}
	// No proven completion. Preserve the branch and all evidence, with a
	// durable explanation; an operator may amend or approve a fresh attempt.
	run.Operation = nil
	if i := taskIndex(run, op.TaskID); i >= 0 {
		op.Merge.UndoMergeAcceptance(&run.Tasks[i])
	}
	pauseMarshal(&run, marshal.Pause{Reason: "interrupted " + op.Kind + " operation " + op.ID, Resolutions: []string{"inspect retained artifacts and amend the plan before retrying"}, Code: marshal.CodeInterruptedOperation, Action: marshal.PauseResume})
	if unapplied {
		// The target never moved: the intent is cleared as unapplied and the
		// run resumes at verification, where a fresh close takes a new
		// operation, current proof and current authority. The checkpoint and
		// receipt stay as audit evidence.
		run.Pause.ResumeState = marshal.Verifying
		run.Pause.Resolutions = []string{"press y and confirm with Enter to verify and deliver again"}
		op.Event.Data["close_outcome"] = "unapplied"
		op.Event.Data["unapplied_operation_id"] = op.ID
		op.Event.Data["cause"] = "interrupted before the target moved"
	}
	op.Event.Type = events.EventTypeMarshalEscalated
	op.Event.Data["reason"] = run.Pause.Reason
	op.Next = &run
	op.HandIn = nil
	if err := s.boundMarshalEvent(&op.Event); err != nil {
		return run, rev, err
	}
	if err := s.completeOperation(ctx, runID, rev, op); err != nil {
		return run, rev, err
	}
	return run, rev + 1, nil
}

// abandonOperation clears only an intent whose effect was refused or failed
// before completion. The caller must retain intents for effects that succeeded.
func (s *MarshalService) abandonOperation(ctx context.Context, runID string, op *marshal.LifecycleOperation) error {
	return s.abandonOperationBecause(ctx, runID, op, "")
}

// abandonOperationBecause is abandonOperation whose escalation names reason,
// a refusal the person can act on; empty keeps the generic reason.
func (s *MarshalService) abandonOperationBecause(ctx context.Context, runID string, op *marshal.LifecycleOperation, reason string) error {
	ctx = context.WithoutCancel(ctx)
	stored, err := s.Store.GetMarshalRun(ctx, s.ProjectID, runID)
	if err != nil {
		return fmt.Errorf("load lifecycle intent for abandonment: %w", err)
	}
	if stored.Value.Operation == nil || stored.Value.Operation.ID != op.ID {
		return nil
	}
	event := stored.Value.Operation.Event
	run := stored.Value
	if i := taskIndex(run, op.TaskID); i >= 0 && run.Operation.Merge.UndoMergeAcceptance(&run.Tasks[i]) && reason == "" {
		reason = "the merge stopped before anything was merged; the hand-in is kept as it was"
	}
	run.Operation = nil
	if op.Kind == "close" && run.Pause != nil && run.Pause.Code == marshal.CodeOperationRecovery {
		// An earlier recovery held the run only for this operation. With the
		// operation gone the finished work can be delivered again.
		run.State, run.Pause = marshal.Verifying, nil
	}
	if err := s.boundMarshalEvent(&event); err != nil {
		return fmt.Errorf("bound stored lifecycle event for abandonment: %w", err)
	}
	event.Data = copyMarshalEventData(event.Data)
	event.Type = events.EventTypeMarshalEscalated
	event.Data["reason"] = "lifecycle effect refused or failed before completion"
	if reason != "" {
		event.Data["reason"] = reason
	}
	if err := s.boundMarshalEvent(&event); err != nil {
		return fmt.Errorf("bound escalated lifecycle event for abandonment: %w", err)
	}
	if err := s.saveMarshalState(ctx, runID, run, stored.Revision, &event, nil, 0); err != nil {
		return fmt.Errorf("save lifecycle abandonment: %w", err)
	}
	return nil
}

// RecoverPendingOperations is called on project startup before any worker can
// be dispatched. Recoverable receipts become state; unresolved intents remain
// visible for operator intervention.
func (s *MarshalService) RecoverPendingOperations(ctx context.Context) error {
	if err := s.requireLifecycleOwner(); err != nil {
		return err
	}
	ids, err := s.Store.MarshalUnfinishedRuns(ctx, s.ProjectID)
	if err != nil {
		return err
	}
	var failures []error
	for _, id := range ids {
		w := s.runWriter(id)
		if w.isActive() {
			continue
		}
		w.mu.Lock()
		if w.isActive() {
			w.mu.Unlock()
			continue
		}
		run, rev, err := s.load(ctx, id)
		if err == nil {
			if run.Operation == nil {
				// Only a start can tell that nobody collects this worker.
				s.announceSavedResults(ctx, id, run)
			}
			run, rev, err = s.recoverOperation(ctx, id, run, rev)
		}
		if err == nil {
			run, rev, err = s.reconcileWorkerSlots(ctx, id, run, rev, false)
		}
		if err == nil {
			run, rev, err = s.endCutOwnerChecks(ctx, id, run, rev)
		}
		if errors.Is(err, errMarshalEventArtifact) {
			failures = append(failures, fmt.Errorf("recover Marshal run %s: %w", id, err))
			w.mu.Unlock()
			continue
		}
		if err == nil {
			err = s.drainRunCommands(ctx, id)
		}
		if err == nil && isExtremeBuild && (run.FinalFixTask != "" || run.FinalCheckRefused()) {
			run, rev, err = s.load(ctx, id)
			if err == nil {
				err = s.recoverRuntimeRefusal(ctx, id, run, rev)
			}
		}
		if err != nil {
			if fresh, freshRev, loadErr := s.load(ctx, id); loadErr == nil {
				run, rev = fresh, freshRev
			}
			if run.State == marshal.AwaitingUser && run.Pause != nil && run.Pause.Code == marshal.CodeStaleBase {
				w.mu.Unlock()
				continue
			}
			pause := marshal.Pause{Reason: err.Error(), Resolutions: []string{"inspect the retained operation and Git references before resolving it"}, Code: marshal.CodeOperationRecovery, Action: marshal.PauseResume}
			if errors.Is(err, ErrStaleBase) {
				taskID := ""
				if run.Operation != nil {
					taskID = run.Operation.TaskID
				}
				pause = staleBasePause(err, taskID)
			}
			pauseMarshal(&run, pause)
			if saveErr := s.save(ctx, id, run, rev); saveErr != nil {
				failures = append(failures, fmt.Errorf("recover Marshal run %s: %w", id, errors.Join(err, saveErr)))
			}
		}
		w.mu.Unlock()
	}
	s.announceOtherSavedResults(ctx, ids)
	s.cleanupClosedRuns(ctx)
	return errors.Join(failures...)
}

// cleanupClosedRuns removes what runs closed by an earlier session, or by a
// build that did not clean up, left behind once delivered. It is best effort.
func (s *MarshalService) cleanupClosedRuns(ctx context.Context) {
	project, err := s.Store.Project(ctx)
	if err != nil || project.DefaultBranch == "" {
		return
	}
	runs, err := s.Store.MarshalRuns(ctx, s.ProjectID)
	if err != nil {
		return
	}
	for id, record := range runs {
		if record.Value.State == marshal.Closed {
			_ = s.cleanupDeliveredRun(ctx, id, record.Value, "refs/heads/"+deliveryBranch(record.Value, project))
		}
	}
}

func unfinishedMarshalOperation(run marshal.Run) error {
	if run.Operation != nil {
		return unfinishedOperationRefusal(run.Operation.Event.RunID, run.Operation)
	}
	return nil
}

func unfinishedOperationRefusal(runID string, op *marshal.LifecycleOperation) error {
	effects := marshal.EffectsUnknown
	if op != nil && op.HandIn != nil {
		effects = marshal.EffectsPartial
	}
	return interruptedOperationRefusal(runID, op, effects, "unfinished lifecycle operation; continue to reconcile it", []string{"continue"})
}

func interruptedOperationRefusal(runID string, op *marshal.LifecycleOperation, effects marshal.RefusalEffects, message string, next []string) error {
	if effects == marshal.EffectsNone || effects == "" {
		effects = marshal.EffectsUnknown
	}
	var holder *marshal.OperationHolder
	if op != nil {
		opRunID := runID
		if opRunID == "" {
			opRunID = op.Event.RunID
		}
		title := "Unfinished " + op.Kind + " operation"
		if op.Kind == "" {
			title = "Unfinished lifecycle operation"
		}
		if op.TaskID != "" {
			title += " for task " + op.TaskID
		}
		holder = &marshal.OperationHolder{
			ID:        op.ID,
			RunID:     opRunID,
			TaskID:    op.TaskID,
			Kind:      op.Kind,
			Title:     title,
			StartedAt: op.Event.At,
		}
	}
	return marshal.NewRefusalError(marshal.RefusalReceipt{
		Code:         marshal.RefusalCodeInterruptedOp,
		Blocker:      holder,
		Effects:      effects,
		NextCommands: next,
		Message:      message,
	}, ErrUnfinishedLifecycleOperation)
}

func copyMarshalEventData(data map[string]any) map[string]any {
	copied := make(map[string]any, len(data))
	for key, value := range data {
		copied[key] = value
	}
	return copied
}

// repairRetainedHandInAttempt renumbers a retained hand-in whose attempt is
// already held by another attempt's record. An earlier build did not count
// returns a reassignment or retry retired, so its hand-in could reuse an
// earlier attempt number and never complete. The hand-in's own attempt is
// the one after every recorded return; nothing else about it changes.
func (s *MarshalService) repairRetainedHandInAttempt(ctx context.Context, runID string, op *marshal.LifecycleOperation) error {
	i := taskIndex(*op.Next, op.TaskID)
	if i < 0 {
		return nil
	}
	stored, err := s.Store.GetMarshalHandIn(ctx, runID, op.TaskID, op.Attempt)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if stored.Value.ResultCommit == op.HandIn.ResultCommit {
		return nil
	}
	t := op.Next.Tasks[i]
	want := 1 + t.EvidenceAttemptBase + taskReturns(t)
	if want <= op.Attempt {
		return fmt.Errorf("retained hand-in %s: attempt %d is held by another attempt; inspect the retained operation", op.ID, op.Attempt)
	}
	if _, err = s.Store.GetMarshalHandIn(ctx, runID, op.TaskID, want); err == nil {
		return fmt.Errorf("retained hand-in %s: attempt %d is held by another attempt; inspect the retained operation", op.ID, want)
	} else if !errors.Is(err, model.ErrNotFound) {
		return err
	}
	op.Attempt = want
	return nil
}

// staleBasePause is the owner pause for a launch refused on a stale base.
func staleBasePause(err error, taskID string) marshal.Pause {
	return marshal.Pause{
		Reason:      err.Error(),
		Resolutions: staleBaseResolutions(err),
		Code:        marshal.CodeStaleBase,
		Action:      marshal.PauseUsePlan,
		TaskID:      taskID,
	}
}

// recoverChecksOnlyClose observes an interrupted checks-only close. Git at
// the recorded after commit finishes the stored close only with the matching
// authorized operation, checkpoint, durable fence record and sealed receipt;
// Git still at the recorded before commit, with no partial checkout update,
// clears the intent as unapplied. When before equals after, ref equality
// proves nothing, so the close is unapplied. Anything else is held for
// inspection.
func (s *MarshalService) recoverChecksOnlyClose(ctx context.Context, runID string, op *marshal.LifecycleOperation, head string) (completed, unapplied bool, err error) {
	if op.DeliveryKind != verification.DeliveredChecksOnly {
		return false, false, fmt.Errorf("unfinished close %s: unknown delivery kind %q; inspect retained operation", op.ID, op.DeliveryKind)
	}
	if head == op.After && op.Before != op.After {
		next := op.Next
		if !op.Authorized || next == nil || next.State != marshal.Closed || next.DeliveryKind != op.DeliveryKind || next.ChecksOnly == nil || next.ChecksOnly.ID != op.ReceiptID || next.ChecksOnly.Digest != op.ReceiptDigest || !next.ChecksOnly.DeliveryEligible() || next.ChecksOnly.Head != op.After || next.ChecksOnly.TargetBefore != op.Before {
			return false, false, fmt.Errorf("unfinished close %s: target advanced without a matching authorized proof; inspect %s", op.ID, op.Target)
		}
		checkpoint, _ := op.Event.Data["checkpoint"].(string)
		if checkpoint == "" {
			return false, false, fmt.Errorf("unfinished close %s: missing close checkpoint; inspect %s", op.ID, op.Target)
		}
		cpCommit, cpErr := gitMarshal(ctx, s.Repository, "rev-parse", "--verify", checkpoint)
		if cpErr != nil || cpCommit != op.Before {
			return false, false, fmt.Errorf("unfinished close %s: close checkpoint %s does not match before commit; inspect %s", op.ID, checkpoint, op.Target)
		}
		passed, fenceErr := s.hasChecksOnlyCloseFence(ctx, runID, op)
		if fenceErr != nil {
			return false, false, fenceErr
		}
		if !passed {
			return false, false, fmt.Errorf("unfinished close %s: missing durable close fence proof; inspect %s", op.ID, op.Target)
		}
		return true, false, nil
	}
	if head != op.Before {
		return false, false, fmt.Errorf("unfinished close %s: target moved; inspect %s", op.ID, op.Target)
	}
	if err := s.closeTargetUntouched(ctx, op, false); err != nil {
		return false, false, err
	}
	return false, true, nil
}

// closeTargetUntouched proves that a close whose target is still at the
// recorded before commit changed nothing in the target's checkout either. The
// checkout moves only after the close is saved as authorized. From then on Git
// may have been stopped halfway through the files, so they have to be as they
// were; keepLocal leaves the owner's own changes outside the delivered paths
// out of it, as a standalone Manual delivery does.
func (s *MarshalService) closeTargetUntouched(ctx context.Context, op *marshal.LifecycleOperation, keepLocal bool) error {
	if !op.Authorized {
		return nil
	}
	checkedOut, err := marshalTargetWorktree(ctx, s.Repository, op.Target)
	if err != nil {
		return fmt.Errorf("unfinished close %s: checkout unreadable; inspect %s: %w", op.ID, op.Target, err)
	}
	if checkedOut == "" {
		return nil
	}
	current, err := gitMarshal(ctx, checkedOut, "rev-parse", "HEAD")
	if err != nil || current != op.Before {
		return fmt.Errorf("unfinished close %s: checkout of %s may be partly updated; inspect it", op.ID, op.Target)
	}
	var changed []string
	if keepLocal {
		status, statusErr := gitMarshalStdout(ctx, checkedOut, "status", "--porcelain=v1", "--untracked-files=all", "--no-renames", "-z")
		if err = statusErr; err == nil {
			changed, err = closePathsChanged(ctx, checkedOut, op, status)
		}
	} else {
		status, statusErr := gitMarshalStdout(ctx, checkedOut, "status", "--porcelain=v1", "--untracked-files=all")
		changed, err = hostgit.SourceStatusChanges(status), statusErr
	}
	if err != nil {
		return fmt.Errorf("unfinished close %s: checkout unreadable; inspect %s: %w", op.ID, op.Target, err)
	}
	if len(changed) != 0 {
		return fmt.Errorf("unfinished close %s: the delivery was cut off and the checkout of %s may be partly updated: %s; the finished work is safe; save changes of your own in these files, put them back as they are in commit %s (delete the new ones), then continue to deliver again", op.ID, op.Target, dirtyNames(changed), op.Before)
	}
	return nil
}

func (s *MarshalService) atLifecycleBoundary(kind, boundary string) error {
	if s.lifecycleBoundary != nil {
		return s.lifecycleBoundary(kind, boundary)
	}
	return nil
}

// verifyAppliedCloseCheckout requires the target's files and index to agree
// with the published commit before recovery acknowledges delivery.
func (s *MarshalService) verifyAppliedCloseCheckout(ctx context.Context, op *marshal.LifecycleOperation, keepLocal bool) error {
	checkedOut, err := marshalTargetWorktree(ctx, s.Repository, op.Target)
	if err != nil {
		return fmt.Errorf("unfinished close %s: cannot read target checkout; inspect %s: %w", op.ID, op.Target, err)
	}
	if checkedOut == "" {
		return nil
	}
	head, headErr := gitMarshal(ctx, checkedOut, "rev-parse", "HEAD")
	status, statusErr := gitMarshalStdout(ctx, checkedOut, "status", "--porcelain=v1", "--untracked-files=all", "--no-renames", "-z")
	clean := status == ""
	if keepLocal && statusErr == nil && !clean {
		clean = closePathsClean(ctx, checkedOut, op, status)
	}
	if headErr != nil || statusErr != nil || head != op.After || !clean {
		return fmt.Errorf("unfinished close %s: target checkout does not match delivered commit; save any local work, then run git -C %q reset --hard %s; confirm HEAD is %s and git status --porcelain is clean, then resume", op.ID, checkedOut, op.After, op.After)
	}
	return nil
}

// A standalone Manual fast-forward can leave local changes outside the
// paths it delivered. Every delivered path must still match the commit.
func closePathsClean(ctx context.Context, dir string, op *marshal.LifecycleOperation, status string) bool {
	changed, err := closePathsChanged(ctx, dir, op, status)
	return err == nil && len(changed) == 0
}

// closePathsChanged returns the entries of a NUL-separated status that touch a
// path the close delivers.
func closePathsChanged(ctx context.Context, dir string, op *marshal.LifecycleOperation, status string) ([]string, error) {
	if status == "" {
		return nil, nil
	}
	paths, err := gitMarshalStdout(ctx, dir, "diff", "--name-only", "--no-renames", "-z", op.Before, op.After)
	if err != nil {
		return nil, err
	}
	var changed []string
	for entry := range strings.SplitSeq(strings.TrimSuffix(status, "\x00"), "\x00") {
		if len(entry) < 4 {
			return nil, fmt.Errorf("unreadable status entry %q", entry)
		}
		for path := range strings.SplitSeq(strings.TrimSuffix(paths, "\x00"), "\x00") {
			if path != "" && pathsOverlap(path, entry[3:]) {
				changed = append(changed, entry)
				break
			}
		}
	}
	return changed, nil
}
