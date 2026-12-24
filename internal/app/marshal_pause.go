package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

func (s *MarshalService) pauseVerificationFailure(ctx context.Context, runID string, cause error) error {
	cause = maskProviderError(cause)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return errors.Join(cause, err)
	}
	if run.State != marshal.Verifying {
		return cause
	}
	machine := "verification stopped: " + cause.Error()
	pause := marshal.Pause{Reason: machine,
		Resolutions: []string{"inspect the retained verification error and artifacts; resolve the reported cause, then continue to rerun verification; if historical Process05 proof is missing, create and approve a new plan and use /marshal use-plan"}, ResumeState: marshal.Verifying, Code: marshal.CodeVerificationStopped, Action: marshal.PauseResume}
	data := map[string]any{"reason": machine, "role": "verification"}
	if errors.Is(cause, errRepositoryVerificationTimeout) {
		pause = safetyPause(marshal.CodeVerificationTimeout, "", machine, marshal.Verifying)
		data["summary"], data["code"] = pause.Reason, pause.Code
	} else if limit, ok := model.LimitOf(cause); ok {
		// The same input would not fit again: the pause names the cap and
		// the split that lets the check run, never a plain retry.
		pause = limitPause(limit, machine)
		data["summary"], data["code"], data["limit"] = pause.Reason, pause.Code, limit
	} else if refused := finalCheckRefusal(cause); refused != nil && standaloneManualRun(run) {
		// The check ended with an answer. In such a run it is advice, and
		// the owner can deliver over it.
		pause.Reason, pause.Resolutions, pause.Detail = refused.reason(), []string{marshal.VerificationNotAcceptedNext}, machine
		pause.Code, pause.RefusedHead = marshal.CodeVerificationFailed, refused.head
		data["summary"], data["code"] = pause.Reason, pause.Code
	} else if internalVerificationStop(cause) && projectcontext.ChangeReason(cause) == "" {
		// The runtime's own run bookkeeping stopped the check; nothing in
		// it is the person's to fix. They read a plain sentence; the raw
		// error stays in the pause detail and the recorded event.
		pause.Reason = "Marshal could not finish checking the run."
		if s.process05Paused != nil && s.process05Paused(ctx, run) {
			pause.Reason = "Marshal could not finish checking the run (part of it was left paused)."
		}
		pause.Resolutions = []string{marshal.VerificationRetry}
		pause.Detail = machine
		data["summary"] = pause.Reason
	} else if reason, next, code, ok := s.verificationVerdictStop(ctx, cause); ok {
		pause.Reason, pause.Resolutions, pause.Detail, pause.Code = reason, []string{next}, machine, code
		bindCheckerFailure(&pause, cause)
		var verdict *architectureNotAcceptedError
		if errors.As(cause, &verdict) {
			verdict.bindPause(&pause)
		}
		data["summary"] = pause.Reason
	} else if reason, next, ok := plainContextVerificationStop(cause); ok {
		pause.Reason, pause.Resolutions, pause.Detail = reason, []string{next}, machine
		data["summary"] = pause.Reason
	}
	pauseMarshal(&run, pause)
	data["resolutions"] = run.Pause.Resolutions
	if err := s.save(ctx, runID, run, rev); err != nil {
		return errors.Join(cause, err)
	}
	return errors.Join(cause, s.record(ctx, runID, "", events.EventTypeMarshalEscalated, data))
}

// internalVerificationStop reports whether a verification stop came from the
// runtime's own execution-run bookkeeping (a run conflict, an invalid run or
// state transition) rather than from a check, a provider or the person's
// project: a retry is the only thing to do about it.
func internalVerificationStop(cause error) bool {
	return errors.Is(cause, execution.ErrRunConflict) || errors.Is(cause, execution.ErrRunInvalid) || errors.Is(cause, execution.ErrInvalidStateTransition)
}

// errRequiredVerifierOutput marks a verifier answer that does not fit the
// required assessment shape. It is the verifier's fault, not a change in the
// project context, and the close can be retried with a fresh verifier turn.
var errRequiredVerifierOutput = errors.New(marshal.RequiredVerifierOutputInvalid)

// memoryContractStaleStop is the plain stop of a final check refused because a
// memory change made the accepted project contract out of date.
const memoryContractStaleStop = "The project contract changed after you confirmed a memory record: accept the updated architecture on the Web Board."

// memoryContractStaleNext is the one action that clears it.
const memoryContractStaleNext = "Accept the updated architecture on the Web Board; then press Enter to run the final check on it."

// verificationVerdictStop names a final-check stop the owner can act on
// beyond a retry: an architecture review that ran and did not accept the
// result (with the obligations and reasons), or a refusal because a memory
// change left the accepted contract out of date.
func (s *MarshalService) verificationVerdictStop(ctx context.Context, cause error) (reason, next, code string, ok bool) {
	var missing *checkerIdentityError
	if errors.As(cause, &missing) {
		return missing.reason, "Choose another ready checker, or fix the checker before running it again.", marshal.CodeVerificationStopped, true
	}
	var notAccepted *architectureNotAcceptedError
	if errors.As(cause, &notAccepted) {
		reason, next = notAccepted.StopReason()
		return reason, next, marshal.CodeVerificationFailed, true
	}
	if (errors.Is(cause, projectcontext.ErrReviewPending) || errors.Is(cause, projectcontext.ErrChanged)) && s != nil && s.runtime != nil && s.runtime.contractMemoryStale(ctx) {
		return memoryContractStaleStop, memoryContractStaleNext, marshal.CodeVerificationStopped, true
	}
	return "", "", "", false
}

// plainContextVerificationStop is the plain sentence and next step for a
// verification stop caused by a required-context or verifier-output refusal,
// whose raw error is only a code. The code itself stays in the pause detail
// and the recorded event.
func plainContextVerificationStop(cause error) (reason, next string, ok bool) {
	if why := RedactApprovalText(projectcontext.ChangeReason(cause)); why != "" {
		return marshal.VerificationChangePrefix + strings.TrimSuffix(why, ".") + ".", marshal.VerificationRetry, true
	}
	for _, code := range []error{projectcontext.ErrReviewPending, projectcontext.ErrChanged, projectcontext.ErrMissing, projectcontext.ErrBudget, projectcontext.ErrInvalid, errRequiredVerifierOutput} {
		if errors.Is(cause, code) {
			return marshal.PlainVerificationStop(code.Error())
		}
	}
	return "", "", false
}

func pauseMarshal(run *marshal.Run, p marshal.Pause) {
	if isExtremeBuild && deferPauseDuringSafetyDecision(run, p) {
		return
	}
	if len(p.RefusedPoints) > 0 && p.Code == marshal.CodeVerificationFailed {
		next := "In chat, say “" + marshal.FinalFixOrder + "” to add a Final check fix task to this run."
		if !isExtremeBuild { // there the owner approves the planner's command first
			next += " The planner can use /marshal amend " + marshal.FinalFixOrder
		}
		if run.FinalFixExhausted() {
			next = "Deliver anyway / Stop"
		}
		p.Resolutions = []string{next}
	}
	run.RetryChecker = ""
	run.OwnerDeliveryException = ""
	run.State = marshal.AwaitingUser
	p.Resolutions = p.DisplayResolutions()
	run.Pause = &p
	if run.FinalCheckOverride() != nil {
		p.Resolutions = append(p.Resolutions, marshal.FinalCheckDeliverNext)
	}
}

// Cancellation leaves approved criteria unresolved, including on runs written
// by older runtimes that treated a cancelled task as completed integration.
func (s *MarshalService) requireUncancelledScope(ctx context.Context, runID string, run marshal.Run, rev int64) error {
	if standaloneManualRun(run) {
		// The owner dropped the task by his own order: there is no approved
		// scope to review again.
		return nil
	}
	for _, task := range run.Tasks {
		if task.State == marshal.Cancelled && !marshal.TaskDropped(run, task) {
			reason := "task " + task.PlanTaskID + " cancelled; approved plan scope requires review"
			pauseMarshal(&run, marshal.Pause{Reason: reason, Resolutions: []string{"create and approve an amended plan that removes or replaces the cancelled task and updates its dependencies, then /marshal use-plan"}, TaskID: task.PlanTaskID, Code: marshal.CodeTaskCancelled, Action: marshal.PauseUsePlan})
			return errors.Join(errors.New(reason), s.save(context.WithoutCancel(ctx), runID, run, rev))
		}
	}
	return nil
}

func reworkDropResolution(taskID string) string {
	return "Drop " + taskID + " with /marshal cancel " + taskID + ", then review and approve the revised plan."
}

func marshalPauseError(run marshal.Run) error {
	if run.Pause == nil {
		return fmt.Errorf("run is awaiting operator intervention; resolve the escalation or amend the plan")
	}
	return fmt.Errorf("run paused: %s; next step: %s", run.Pause.DisplayReason(), strings.Join(run.Pause.DisplayResolutions(), "; "))
}

func integrationTaskID(runID string, run marshal.Run) string {
	if run.ArtifactRevision > 0 {
		return fmt.Sprintf("TASK-%s-r%d-integration", runID, run.ArtifactRevision)
	}
	return "TASK-" + runID + "-integration"
}

// IntegrationBranch is the branch that holds a run's merged work.
func IntegrationBranch(runID string, run marshal.Run) string { return integrationBranch(runID, run) }

func integrationBranch(runID string, run marshal.Run) string {
	if run.ArtifactRevision > 0 {
		return fmt.Sprintf(statepath.RefName+"/%s/r%d/integration", runID, run.ArtifactRevision)
	}
	return statepath.RefName + "/" + runID + "/integration"
}

// marshalTaskBranch is shared by initial planning and revised artifacts. L2
// Process05 admission must validate the stored task using this same identity.
func marshalTaskBranch(runID, taskID string, revision int64) string {
	if revision > 0 {
		return fmt.Sprintf(statepath.RefName+"/%s/r%d/%s", runID, revision, taskID)
	}
	return statepath.RefName + "/" + runID + "/" + taskID
}

func validateMarshalTaskIdentity(runID string, t marshal.Task) error {
	parts := strings.Split(t.Branch, "/")
	if !marshalIdentifier(runID) {
		return fmt.Errorf("invalid Marshal task identity")
	}
	if err := plan.ValidateTaskID(t.PlanTaskID); err != nil {
		return err
	}
	branch := t.Branch
	if statepath.LegacyRefName != "" && strings.HasPrefix(branch, statepath.LegacyRefName+"/") {
		// A run started before the prefix was renamed keeps its branches.
		branch = statepath.RefName + strings.TrimPrefix(branch, statepath.LegacyRefName)
		parts = strings.Split(branch, "/")
	}
	if branch == marshalTaskBranch(runID, t.PlanTaskID, 0) {
		return nil
	}
	if len(parts) == 4 {
		var revision int64
		if _, err := fmt.Sscanf(parts[2], "r%d", &revision); err == nil && revision > 0 && branch == marshalTaskBranch(runID, t.PlanTaskID, revision) {
			return nil
		}
	}
	revised := statepath.RefName + "/" + runID + "/r<positive revision>/" + t.PlanTaskID
	return fmt.Errorf("process 05: invalid Marshal task branch: expected %q or %q, found %q",
		marshalTaskBranch(runID, t.PlanTaskID, 0), revised, t.Branch)
}

func taskArtifactID(runID string, t marshal.Task) string {
	parts := strings.Split(t.Branch, "/")
	if len(parts) == 4 {
		return worktreeTaskID(runID, parts[2]+"-"+t.PlanTaskID)
	}
	return worktreeTaskID(runID, t.PlanTaskID)
}

// RunNoticeCategory is the outbox category of run notices.
const RunNoticeCategory = "run"

// Run notice states. A stop the person asked for, a pause for a cause and a
// resume that did not go through are told apart.
const (
	RunNoticePaused       = "paused"
	RunNoticeStopped      = "stopped"
	RunNoticeResumeFailed = "resume_failed"
)

// RunNotice is the redacted, durable announcement of a run transition the
// person or the Marshal must act on. It is delivered at least once to each
// consumer and deduplicated by EventID.
type RunNotice struct {
	Attempt      int    `json:"attempt,omitempty"`
	ResultCommit string `json:"resultCommit,omitempty"`
	EventID      string `json:"eventId"`
	RunID        string `json:"runId"`
	TaskID       string `json:"taskId,omitempty"`
	State        string `json:"state"`
	Code         string `json:"code"`
	Summary      string `json:"summary"`
	Detail       string `json:"detail,omitempty"`
	Next         string `json:"next,omitempty"`
	// Limit is the byte cap behind a limit pause, the same one the pause
	// and the Marshal's tool errors carry.
	Limit *model.Limit `json:"limit,omitempty"`
	At    time.Time    `json:"at"`
}

// TaskNoticeCategory is the outbox category of task progress notices.
const TaskNoticeCategory = "task"

// Task progress notice states, in the order a task moves through them. A
// worker's exit only says the worker stopped; the task is complete only
// once it is merged after its required review.
const (
	TaskNoticeWorkerExited   = "worker_exited"
	TaskNoticeHandedIn       = "handed_in"
	TaskNoticeReviewReturned = "review_returned"
	TaskNoticeReviewAccepted = "review_accepted"
	TaskNoticeMergeRefused   = "merge_refused"
	TaskNoticeMerged         = "merged"
)

// announceTask records one task progress notice after the state it reports
// is saved. Its ID names the run, task, attempt and the event that moved the
// task, so a repeat of the same event records nothing. A failed write is
// reported as activity; the saved state stays as it is.
func (s *MarshalService) announceTask(ctx context.Context, runID, taskID string, attempt int, state, eventID, summary, next string) {
	if eventID == "" {
		return
	}
	n := RunNotice{EventID: taskNoticeID(runID, taskID, attempt, state, eventID), RunID: runID, TaskID: taskID, State: state, Code: state,
		Summary: boundedRedacted(summary, 500), Next: boundedRedacted(next, 500)}
	if err := s.recordNotice(ctx, TaskNoticeCategory, n); err != nil && s.RecordActivity != nil {
		s.RecordActivity("task notice for " + runID + " not recorded: " + RedactApprovalText(err.Error()))
	}
}

func taskNoticeID(runID, taskID string, attempt int, state, eventID string) string {
	return fmt.Sprintf("run:%s:task:%s:attempt:%d:%s:%s", runID, taskID, attempt, state, eventID)
}

// runNoticeDetailLimit bounds the raw cause a pause keeps for the inspector.
const runNoticeDetailLimit = 2000

func boundedRedacted(s string, limit int) string {
	s = RedactApprovalText(s)
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "") + "…"
	}
	return s
}

// pauseStageFailure turns a recoverable failure of an Execute stage into a
// saved pause the person resumes from, with the task's attempt kept. The
// person's own stop, an interruption or shutdown, a conflicting writer and a
// run that already waits for the person (a safety pause among them) are left
// as they are. Unwrap preserves the cause. A failed save is joined to it
// so the failure stays visible, and the next resume reconciles the run.
func (s *MarshalService) pauseStageFailure(ctx context.Context, runID, stage string, cause error) error {
	cause = maskProviderError(cause)
	if cause == nil || ctx.Err() != nil || errors.Is(cause, context.Canceled) || errors.Is(cause, model.ErrConflict) || presentedStop(cause) {
		return cause
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	run, rev, err := s.load(wctx, runID)
	if err != nil {
		return cause
	}
	switch run.State {
	case marshal.AwaitingUser, marshal.Closed, marshal.Drafting, marshal.Verifying:
		return cause
	}
	if unfinishedMarshalOperation(run) != nil {
		return cause
	}
	pause := marshal.Pause{ResumeState: run.State, Action: marshal.PauseResume, Detail: boundedRedacted(stage+": "+cause.Error(), runNoticeDetailLimit), Resolutions: []string{"Press Enter to try again. The task's attempt is kept."}}
	limit, limited := model.LimitOf(cause)
	switch {
	case limited:
		pause = limitPause(limit, pause.Detail)
		if stage == "review" {
			pause.TaskID = firstMarshalTask(run, marshal.HandedIn)
		} else {
			pause.TaskID = firstMarshalTask(run, marshal.Dispatched)
		}
	case stage == "review":
		pause.Code, pause.TaskID = marshal.CodeReviewFailed, firstMarshalTask(run, marshal.HandedIn)
		pause.Reason = "Marshal could not review the handed-in work."
	case stage == "merge":
		pause.Code, pause.TaskID = marshal.CodeMergeFailed, firstMarshalTask(run, marshal.Accepted)
		pause.Reason = "Marshal could not merge the accepted work."
	case stage == "commands":
		pause.Code = marshal.CodeCommandsBlocked
		pause.Reason = "Marshal could not apply the queued run commands; new starts are held."
	default:
		pause.Code = marshal.CodeDispatchFailed
		pause.Reason = "Marshal could not start a worker or record its hand-in."
	}
	if !modelChoicePause(&pause, cause) && pause.TaskID != "" {
		pause.Reason = strings.TrimSuffix(pause.Reason, ".") + " (task " + pause.TaskID + ")."
	}
	var adapter *ACPAdapterProblem
	if errors.As(cause, &adapter) {
		// Nothing is wrong with the task: what the provider needs is missing here.
		pause.Reason = adapter.Line
		pause.Resolutions = []string{"Marshal's card about the adapter has the next step. Then press Enter to try again. The task's attempt is kept."}
	}
	pauseMarshal(&run, pause)
	if err := s.save(wctx, runID, run, rev); err != nil {
		return errors.Join(cause, err)
	}
	data := map[string]any{"reason": pause.Reason, "summary": pause.Reason, "detail": pause.Detail, "code": pause.Code, "stage": stage}
	if limited {
		data["limit"] = limit
	}
	return errors.Join(cause, s.record(wctx, runID, pause.TaskID, events.EventTypeMarshalEscalated, data))
}

// limitPause is the pause for an input that cannot fit a byte cap. It names
// what reached the cap and both sizes, and its next step is the limit's own
// split or inspection: the same input would not fit on a retry.
func limitPause(limit model.Limit, detail string) marshal.Pause {
	subject := limit.Subject
	if subject == "" {
		subject = limit.Kind
	}
	reason := fmt.Sprintf("Marshal stopped: the %s needs %d bytes, more than the %d-byte limit.", subject, limit.ActualBytes, limit.CapBytes)
	next := limit.Action
	if next == "" {
		next = "Split the work so this part is smaller, approve the amended plan, then /marshal use-plan."
	}
	return marshal.Pause{Code: marshal.CodeLimitExceeded, Action: marshal.PauseUsePlan, Reason: reason, Resolutions: []string{next}, Detail: boundedRedacted(detail, runNoticeDetailLimit), Limit: &limit}
}

// awaitingApproval marks a step that stopped because the person has not
// given an approval it needs yet. It keeps the approval source's own text.
type awaitingApproval struct{ err error }

func (e awaitingApproval) Error() string { return e.err.Error() }
func (e awaitingApproval) Unwrap() error { return e.err }

// presentedStop reports a stop that already carries its own cause and next
// step for the person: a stop with a stated reason, an operation refusal, a
// task waiting for its approval, or a refusal of the project's required
// context, which a retry cannot clear until the context is put right. Those
// stop execution as they are.
func presentedStop(err error) bool {
	if _, limited := model.LimitOf(err); limited {
		return false
	}
	var known interface{ StopReason() (string, string) }
	var refusal *marshal.RefusalError
	var waiting awaitingApproval
	if errors.As(err, &known) || errors.As(err, &refusal) || errors.As(err, &waiting) || strings.Contains(err.Error(), "process 05:") {
		return true
	}
	_, _, contextRefusal := plainContextVerificationStop(err)
	return contextRefusal
}

func firstMarshalTask(run marshal.Run, state marshal.TaskState) string {
	for _, t := range run.Tasks {
		if t.State == state {
			return t.PlanTaskID
		}
	}
	return ""
}

// assignPauseNotice gives a pause about to be saved its notice ID. A pause
// already saved keeps its ID, so a stale copy saved again does not announce
// it twice. It reports whether this save announces a new pause.
func (s *MarshalService) assignPauseNotice(ctx context.Context, runID string, run *marshal.Run) bool {
	if run.Pause == nil || run.Pause.NoticeID != "" {
		return false
	}
	if stored, _, err := s.readRun(ctx, runID); err == nil && stored.Pause != nil && stored.Pause.NoticeID != "" &&
		stored.Pause.Code == run.Pause.Code && stored.Pause.Reason == run.Pause.Reason && stored.Pause.TaskID == run.Pause.TaskID &&
		stored.Pause.ArchitectureNAReview == run.Pause.ArchitectureNAReview &&
		(run.Pause.Code != marshal.CodeLaneAdmission || stored.Pause.Detail == run.Pause.Detail) {
		run.Pause.NoticeID = stored.Pause.NoticeID
		return false
	}
	id, err := model.NewID("")
	if err != nil {
		return false
	}
	run.Pause.NoticeID = "run:" + runID + ":pause:" + id
	return true
}

// pauseNotice is the notice for a saved pause.
func pauseNotice(runID string, p marshal.Pause, at time.Time) RunNotice {
	state := RunNoticePaused
	if strings.HasPrefix(p.Reason, "operator requested stop") {
		state = RunNoticeStopped
	}
	summary := boundedRedacted(p.DisplayReason(), 500)
	if p.Code == marshal.CodeVerificationFailed {
		summary = RedactApprovalText(p.DisplayReason())
	}
	n := RunNotice{EventID: p.NoticeID, RunID: runID, TaskID: p.TaskID, State: state, Code: p.Code,
		Summary: summary, Next: boundedRedacted(strings.Join(p.DisplayResolutions(), "; "), 500), Limit: p.Limit, At: at}
	if p.Code == marshal.CodeLaneAdmission {
		n.Detail = p.Detail
	}
	return n
}

// noticeProjectID is the project the notice outbox is read under.
func (s *MarshalService) noticeProjectID() string {
	if s.runtime != nil {
		return s.runtime.ProjectIdentity()
	}
	return s.ProjectID
}

// recordRunNotice writes a run notice to the durable outbox with its audit
// event in one transaction. A repeated event ID records nothing.
func (s *MarshalService) recordRunNotice(ctx context.Context, n RunNotice) error {
	return s.recordNotice(ctx, RunNoticeCategory, n)
}

func (s *MarshalService) recordNotice(ctx context.Context, category string, n RunNotice) error {
	if s == nil || s.Store == nil || n.EventID == "" {
		return nil
	}
	if n.At.IsZero() {
		n.At = s.clock()
	}
	write, err := s.noticeWrite(category, n)
	if err != nil {
		return err
	}
	_, err = s.Store.RecordNoticeWithEvent(context.WithoutCancel(ctx), write.Entry, write.Event)
	return err
}

func (s *MarshalService) noticeWrite(category string, n RunNotice) (store.NoticeWrite, error) {
	payload, err := json.Marshal(n)
	if err != nil {
		return store.NoticeWrite{}, err
	}
	data := map[string]any{"run_id": n.RunID, "task_id": n.TaskID, "state": n.State, "code": n.Code, "summary": n.Summary, "next": n.Next}
	if n.Detail != "" {
		data["detail"] = n.Detail
	}
	entry := store.NoticeOutboxEntry{EventID: n.EventID, ProjectID: s.noticeProjectID(), RunID: n.RunID, TaskID: n.TaskID, Category: category,
		Transition: n.State, PhaseOrder: 1, Status: n.Code, Command: n.Next, Summary: n.Summary, PayloadJSON: string(payload), CreatedAt: n.At}
	return store.NoticeWrite{Entry: entry, Event: model.Event{ID: n.EventID, Type: "marshal.run_notice", ProjectID: s.ProjectID, Timestamp: n.At, Data: data}}, nil
}

// announcePause records the notice of a pause just saved. The pause is
// already durable: a failed notice write is reported as activity and is
// recorded again when notices are next delivered.
func (s *MarshalService) announcePause(ctx context.Context, runID string, p marshal.Pause) {
	if err := s.recordRunNotice(ctx, pauseNotice(runID, p, s.clock())); err != nil && s.RecordActivity != nil {
		s.RecordActivity("run notice for " + runID + " not recorded yet: " + RedactApprovalText(err.Error()))
	}
}

// reconcileRunNotices records the notice of every saved pause whose notice
// write was lost, for example to a crash between the two writes.
func (s *MarshalService) reconcileRunNotices(ctx context.Context, runID string) error {
	if s == nil || s.Store == nil {
		return nil
	}
	runs, err := s.Store.MarshalRuns(ctx, s.ProjectID)
	if err != nil {
		return err
	}
	for id, rec := range runs {
		if runID != "" && id != runID {
			continue
		}
		if p := rec.Value.Pause; rec.Value.State == marshal.AwaitingUser && p != nil && p.NoticeID != "" {
			if err := s.recordRunNotice(ctx, pauseNotice(id, *p, s.clock())); err != nil {
				return err
			}
		}
	}
	return nil
}

// noteResumeFailure records a notice for a resume that did not go through.
// The run's own pause is kept. Repeats of the same failure on the same pause
// share one notice.
func (s *MarshalService) noteResumeFailure(ctx context.Context, runID string, cause error) {
	if cause == nil || ctx.Err() != nil || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return
	}
	run, _, err := s.readRun(context.WithoutCancel(ctx), runID)
	if err != nil {
		return
	}
	n := RunNotice{RunID: runID, State: RunNoticeResumeFailed, Code: "resume_failed", Summary: boundedRedacted("Resume did not go through: "+redactWorkerDiagnostic(cause.Error()), 500), Next: "Resolve the reported cause, then choose Ctrl+K Continue or use the Web Continue button."}
	anchor := string(run.State)
	if run.Pause != nil {
		n.TaskID, n.Code = run.Pause.TaskID, run.Pause.Code
		anchor = run.Pause.NoticeID
		if next := strings.Join(run.Pause.DisplayResolutions(), "; "); next != "" {
			n.Next = boundedRedacted(next, 500)
		}
	}
	sum := sha256.Sum256([]byte(anchor + "\x00" + n.Summary))
	n.EventID = "run:" + runID + ":resume-failed:" + hex.EncodeToString(sum[:8])
	if err := s.recordRunNotice(ctx, n); err != nil && s.RecordActivity != nil {
		s.RecordActivity("run notice for " + runID + " not recorded: " + RedactApprovalText(err.Error()))
	}
}
