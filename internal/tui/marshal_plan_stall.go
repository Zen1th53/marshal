package tui

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// The Board reports a stalled approval, dispatch or review once the run
// has made no progress for planStallBound.

// planStallBound is how long an imported plan may wait for its approval, or
// an approved plan for its first worker, or a hand-in for its reviewer,
// before the Board asks the owner.
var planStallBound = 5 * time.Minute

// stallWatch remembers since when the Board has seen the current run stuck
// in the same way.
type stallWatch struct {
	mu      sync.Mutex
	key     string
	since   time.Time
	retried map[string]bool // present while submitting, true once submitted or refused
}

// planStall is a run that has not moved: why, and since when. reason is a
// format with one %s for the time it has not moved.
type planStall struct {
	since      time.Time
	reason     string
	retry      control.MarshalResume
	retrySpent bool
}

func (s *planStall) overdue(now time.Time) bool {
	return s != nil && now.Sub(s.since) > planStallBound
}

func (s *planStall) ownerTurn(now time.Time) bool {
	return s.overdue(now) && (s.retry.StalledTask == "" || s.retrySpent)
}

// stallCondition names how the run on the Board is stuck, "" when it is
// not: an imported plan nobody approved, queued work with no worker, or
// hand-ins and queued work with no reviewer or live lane. Nothing is paused
// and nothing else waits for the owner (a limits card or a gate is the ask).
func stallCondition(in flowIn) (key, reason string) {
	if !in.hasRun || in.fixingPlan() || in.panel == nil || in.panel.RunID == "" {
		return "", ""
	}
	if in.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		// A Manual run never moves by itself: its idle tasks wait for the
		// owner's command (manualTurn), not for a worker that never comes.
		return "", ""
	}
	b := in.v.board
	if b.Run.UserPaused || in.run.Pause != nil || in.v.ownerWaits() {
		return "", ""
	}
	if _, ok := in.v.stopNotice(); ok {
		return "", ""
	}
	c := countTasks(b.Tasks)
	switch runState(in.run, b) {
	case marshal.Drafting:
		if c.total == 0 {
			return "", ""
		}
		return "approve:" + in.panel.RunID, "plan in, not approved by the Marshal for %s"
	case marshal.Approved, marshal.Dispatching, marshal.Reviewing:
		open := c.total - c.merged - c.cancelled
		if open == 0 || in.v.liveLanes() > 0 {
			return "", ""
		}
		if c.review > 0 && c.queued+c.review == open && !b.Run.Driving {
			return "review:" + in.panel.RunID, "hand-in waiting for review for %s"
		}
		if c.queued != open {
			return "", ""
		}
		return "dispatch:" + in.panel.RunID, "no worker on the queued tasks for %s"
	}
	return "", ""
}

// stallSince returns the stall the Board sees now, timing it from the first
// frame that saw it; any change of condition or run starts it again.
func (w *Workspace) stallSince(key, reason string, now time.Time) *planStall {
	s := &w.stall
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == "" {
		s.key, s.since = "", time.Time{}
		return nil
	}
	if s.key != key {
		s.key, s.since = key, now
	}
	return &planStall{since: s.since, reason: reason, retrySpent: s.retried[key]}
}

// stallAsk is the owner's line for an overdue stall: a short sentence with
// the time in it.
func stallAsk(s *planStall, now time.Time) string {
	return fmt.Sprintf(s.reason, goalElapsed(now.Sub(s.since))) + ": open the Marshal chat"
}

func (s *planStall) taskWait(now time.Time) string {
	if !s.overdue(now) || s.retry.StalledTask == "" {
		return ""
	}
	return fmt.Sprintf("%s waiting for a worker for %s", cleanBoard(s.retry.StalledTask), goalElapsed(now.Sub(s.since)))
}

func (w *Workspace) recoverBoardStall() {
	p := w.marshalPanel()
	if w.executionClient == nil || p == nil || w.marshalDriving(p.RunID) || app.StalledTaskRetry(p.run).StalledTask == "" {
		return
	}
	in := w.flowInputs()
	if !in.v.board.Run.Driving && in.stall.taskWait(in.now) != "" && !in.stall.retrySpent {
		w.retryStalledTask(in.panel.RunID, in.stall.retry)
	}
}

func (w *Workspace) retryStalledTask(runID string, retry control.MarshalResume) {
	key := retry.StallRetryKey(runID)
	w.stall.mu.Lock()
	if _, seen := w.stall.retried[key]; seen {
		w.stall.mu.Unlock()
		return
	}
	if w.stall.retried == nil {
		w.stall.retried = make(map[string]bool)
	}
	w.stall.retried[key] = false
	w.stall.mu.Unlock()
	spend := func() {
		w.stall.mu.Lock()
		w.stall.retried[key] = true
		w.stall.mu.Unlock()
		w.requestRepaint()
	}
	if !w.startBackground(w.workers.context(), func(ctx context.Context) {
		// Submit also returns the durable receipt if another Board or an
		// earlier session already spent this retry.
		// No one pressed a key for it, so it does not carry the owner.
		retry.ByItself = true
		receipt, err := w.executionClient.Submit(ctx, control.Command{
			RequestID: key, IdempotencyKey: key, TargetID: runID, Operation: retry,
		})
		spend()
		if err != nil {
			w.RecordActivity("Could not restart stalled task " + retry.StalledTask + ": " + err.Error())
		} else if receipt.RequestID == key && receipt.State == control.Accepted {
			w.RecordActivity("Retrying stalled task " + retry.StalledTask + ".")
		}
	}) {
		spend()
	}
}

// planImportedNotice is what the Marshal chat is told when its plan is in
// and no approval of it is pending.
func planImportedNotice(runID string, tasks int) string {
	return marshalNotePrefix + fmt.Sprintf("The runtime imported your plan draft: run %s with %s. It is waiting for your approval and no task starts until it applies. Send the approve proposal {\"action\":\"approve\"} now, through the same channel as your earlier proposals.", runID, count(tasks, "task", "tasks"))
}

const assessingPlanApproval = "assessing plan approval"

// publishImportedPlan keeps the architecture queued until the imported plan
// has been assessed, even if a Board refresh falls between the two steps.
func (w *Workspace) publishImportedPlan(ctx context.Context, m *marshalSession, service *app.MarshalService, runID, provider string, run marshal.Run) string {
	if run.AmendmentPendingResume {
		note := "Amended plan ready for your review. Approve it, then resume from the paused card."
		if reworkDraft(run) {
			note = reworkReady
		} else if run.Pause != nil && run.Pause.Code == marshal.CodeOwnerChange {
			note = "The changed plan is ready for your review. Approve it and the run continues on its merged work."
		}
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, note))
		return note
	}
	ready := "plan ready: " + count(len(run.Tasks), "task", "tasks")
	auto := editionExtreme && run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto
	note := ready
	if auto {
		note = assessingPlanApproval
	}
	panel := newMarshalPanel(runID, provider, run, note)
	w.marshalPublish(m, runID, panel)
	result := w.finishPlanImport(ctx, service, runID, run)
	if auto {
		w.mu.Lock()
		if current := w.state.Marshal; current != nil && current.RunID == runID && current.Note == assessingPlanApproval &&
			current.run.PlanID == run.PlanID && current.run.PlanVersion == run.PlanVersion {
			next := *current
			next.Note = ready
			w.state.Marshal = &next
		}
		w.mu.Unlock()
		w.requestRepaint()
	}
	return result
}

// finishPlanImport approves only the snapshot of the run just written.
func (w *Workspace) finishPlanImport(ctx context.Context, service *app.MarshalService, runID string, imported marshal.Run) string {
	if !editionExtreme || imported.Settings.EffectiveWorkMode() != marshal.WorkModeAuto {
		return w.afterPlanImported(runID, len(imported.Tasks))
	}
	snapshot, err := service.PlanApprovalSnapshot(ctx, runID)
	if err != nil {
		return "Imported plan approval failed: " + err.Error()
	}
	digest := ""
	if imported.Pack != nil {
		digest = imported.Pack.Digest
	}
	if snapshot.Revision != 1 || snapshot.PlanID != imported.PlanID || snapshot.PlanVersion != imported.PlanVersion || snapshot.BaseCommit != imported.BaseCommit || snapshot.PackDigest != digest {
		return "Imported plan approval skipped: " + model.ErrConflict.Error()
	}
	if readiness := w.runReadiness(imported); readiness.NeedsConfirmation {
		err := w.queueMarshalRunProposal(marshalProposal{
			action:   "approve",
			reviewed: &snapshot,
			imported: &importedPlanConfirmation{runID: runID, readiness: readiness},
		})
		if err != nil {
			return "Imported plan confirmation could not be requested: " + err.Error()
		}
		return "The imported plan is waiting for your confirmation of reduced guarantees."
	}
	message, err := w.approveImportedPlan(ctx, service, runID, snapshot)
	if err != nil && message == "" {
		return "Imported plan approval failed: " + err.Error()
	}
	return message
}

type importedPlanConfirmation struct {
	runID     string
	readiness marshal.Readiness
}

func (w *Workspace) approveImportedPlan(ctx context.Context, service *app.MarshalService, runID string, snapshot app.PlanApprovalSnapshot) (string, error) {
	a, ok := w.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.localControl == nil {
		return "", errors.New("owner authority is unavailable")
	}
	owner := a.localControl.Context(ctx)
	if w.executionClient != nil {
		if w.executionHost != nil {
			if err := w.executionHost.BindMarshal(runID, service); err != nil {
				return "", err
			}
		}
		id := "imported-plan-" + runID + "-" + snapshot.PlanID
		if _, err := w.executionClient.Submit(owner, control.Command{RequestID: id, IdempotencyKey: id, ProjectID: a.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: runID, ExpectedRevision: snapshot.Revision, Operation: control.MarshalApprove{Reviewed: snapshot, Imported: true}}); err != nil {
			return "", err
		}
		return "The imported plan was submitted for automatic approval.", nil
	}
	if _, err := service.ApproveImportedPlan(owner, runID, snapshot); err != nil {
		return "", err
	}
	message, err := w.marshalApproveReviewed(owner, &snapshot, runID)
	if err != nil {
		return "Imported plan approved. " + err.Error(), err
	}
	return "Imported plan approved. " + message, nil
}

// afterPlanImported finishes an import: it applies an approval the Marshal
// already sent, or else wakes the Marshal for it. It returns the Activity
// line, which says the tasks start only when an approval was applied.
func (w *Workspace) afterPlanImported(runID string, tasks int) string {
	if w.queueMarshalPlanApproval() {
		return planReadyActivity(tasks, true)
	}
	notice := planImportedNotice(runID, tasks)
	if view, err := openMarshalInbox(w.workDir); err == nil {
		if view.write(fmt.Sprintf("## runtime · %s · plan imported\n\n%s\n", time.Now().UTC().Format(time.RFC3339), notice)) == nil {
			_ = view.trim()
		}
	}
	// In Manual (default edition) the approval JSON is never typed into
	// the owner's chat; the inbox note and the Board carry it.
	if !w.manualChatFree(w.workers.context()) {
		w.tellMarshal(notice)
	}
	return planReadyActivity(tasks, false)
}

// tellMarshal wakes the Marshal through the runtime notice path, off the
// caller's locks and on the workspace's own context (a short caller context
// ended the delivery before the chat got it, see tellMarshalRunClosed).
// Without an open chat the inbox note waits for the Marshal's next turn.
// draftTell replaces the delivery in tests.
func (w *Workspace) tellMarshal(text string) { w.tellMarshalUnless(text, nil) }

// tellMarshalUnless is tellMarshal for a note that is not sent once settled says
// that its matter is over.
func (w *Workspace) tellMarshalUnless(text string, settled func() bool) {
	if w.manualChatFree(context.Background()) {
		// Manual (default edition): nothing typed into the owner's chat
		// on the runtime's own initiative (noticeToMarshal).
		return
	}
	if w.draftTell != nil {
		if settled == nil || !settled() {
			w.draftTell(text)
		}
		return
	}
	if w.sayPane() == "" && !w.nativeChatActive() {
		return
	}
	ctx := w.workers.context()
	w.startBackground(ctx, func(context.Context) {
		w.noticeUnless(ctx, text, settled)
	})
}
