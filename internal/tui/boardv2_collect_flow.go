package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// collectV2Flow fills the top bar, the NOW line, Plan, Lanes, Tasks, Inbox, Activity and the Marshal steps of the Board v2 view model. A field left at its zero
// value renders as "not known yet".
//
// It runs per frame from the persisted Manual attempts and in-memory projections (the published run
// panel, the inbox queue, the cards, the notes, the Marshal's steps (the
// step log is read once, then on the chat monitor's tick), the
// milestone and architecture snapshots the followers keep). It must be called without w.mu held.
func (w *Workspace) collectV2Flow(b *vm.Board, in flowIn) string {
	b.Now = in.now
	b.LastRun = in.lastRun
	b.Top = flowTop(in)
	b.NowLine = flowNowLine(in)
	for _, echo := range w.sayEchoList() {
		if !echo.Runtime && (echo.State == sayQueued || echo.State == saySending) {
			b.NowLine.ChatQueued = true
			break
		}
	}
	b.Plan = flowPlan(in)
	settleStages(in, b.Plan.Stages)
	b.Plan.Goal = runGoalText(in)
	b.Lanes = flowLanes(in)
	earlier := in.otherManualRuns()
	hasReviewWait := func(run marshal.Run) bool {
		for _, task := range run.Tasks {
			if task.PendingReviewWait(app.MarshalReviewAttempt(task)) != nil {
				return true
			}
		}
		return false
	}
	if w.runtime != nil {
		hasWait := hasReviewWait(in.run)
		for _, saved := range earlier {
			hasWait = hasWait || hasReviewWait(saved.panel.run)
		}
		if hasWait {
			in.reviewProviders = w.runtime.ReviewProviderOptions(w.workers.context())
		}
	}
	b.CurrentRunID = ""
	// A drafting placeholder can already have an ID before it has a run.
	if in.hasRun && in.panel != nil && in.panel.run.State != "" && !in.v.board.Stale &&
		in.panel.RunID == in.v.board.Run.ID && (!in.lastRun || in.panel.run.State == marshal.Closed) {
		b.CurrentRunID = vm.DisplayRunID(in.panel.RunID)
	}
	b.Tasks = flowTasks(in)
	ids := make([]string, 0, len(earlier))
	for _, saved := range earlier {
		ids = append(ids, saved.panel.RunID)
	}
	shortIDs := shortRunIDs(ids)
	for i, saved := range earlier {
		p := saved.panel
		other := flowIn{now: in.now, hasRun: true, run: p.run, panel: p, manual: marshal.ManualSafeguardsOptional, reviewProviders: in.reviewProviders}
		other.v.board = p.Board
		other.v.manualMerges = p.manualMerges
		other.v.cutOffs, other.v.failedBuilds = p.cutOffs, p.failedBuilds
		tasks := flowTasks(other)
		if in.scopesManualRuns() {
			b.EarlierRuns = append(b.EarlierRuns, vm.RunTasks{ID: p.RunID, Tasks: tasks})
			continue
		}
		for _, task := range tasks {
			task.ID = p.RunID + "/" + task.ID
			task.Title += " (" + shortIDs[i] + ")"
			b.Tasks = append(b.Tasks, task)
		}
	}

	b.Waiting = runWaiting(in)
	b.Approvals = flowApprovals(in)
	b.Inbox = flowInbox(in)
	b.Activity = flowActivity(in)
	w.collectManualAttempts(b, in.panel)
	b.Steps = stepsView(in.steps, in.lastCall, in.stepsModel, in.now)
	if in.chatBlocksPlanning() {
		return in.plannerError
	}
	return ""
}

// planningFailedForNoGoal: a /marshal plan run that failed because no goal
// existed yet.
func planningFailedForNoGoal(p *MarshalPanel) bool {
	detail, failed := strings.CutPrefix(p.Note, "planning failed: ")
	return failed && strings.Contains(detail, model.ErrGoalNotFound.Error())
}

// flowInputs gathers what the flow collector reads, once per frame.
func (w *Workspace) flowInputs() flowIn {
	state := w.GetUIState()
	in := flowIn{now: boardNow(), version: w.buildVersion(), project: filepath.Base(w.providerRoot())}
	if runs := w.manualRunHistory.Load(); runs != nil {
		in.manualRuns = *runs
	}
	in.chatStartFailed = w.marshalMCPLaunchFailure() != ""
	in.plannerError = w.plannerPaneError()
	p := w.workFlowPanel(state)
	in.hasRun = p != nil
	if p == nil {
		p = &MarshalPanel{}
	}
	if detail, failed := strings.CutPrefix(p.Note, "planning failed: "); failed {
		in.plannerError = firstNonEmpty(in.plannerError, hideMarshalProtocol(w.redactedLabel(cleanBoard(detail))))
	}
	in.panel = p
	in.run = p.run
	if in.run.State == "" {
		in.run.State = p.State
	}
	in.lastRun = closedManualFlowPanel(p)
	v := w.stopVisual(p)
	v.board = w.boardWithLiveReviews(p)
	v.now = in.now
	v.board.Inbox, v.finalization = w.runBoardInbox(p, in.now)
	v.gates = w.ownerGates(p)
	v.ask, v.req, v.change, v.next = w.currentAsk(), w.currentReq(), w.currentChange(), w.currentNext()
	// Flow uses only the alert identity and its immutable opening time.
	v.guard = w.guardAlertNow()
	in.v = v
	in.archPending = w.architectureAcceptPending()
	if !in.archPending {
		// The revision waits for the owner (the same rule the Accept keeps)
		// but its review is not up: From you says why and which key opens it.
		if pending, waits := w.pendingRevisionWaiting(); waits {
			in.archReviewFailed = w.pendingReviewWait(pending, in.now)
		}
	}
	in.memoryAwaiting = w.memoryAwaitingNow(in.now)
	in.planning = w.planningNow(!in.hasRun, state.Goal)
	if goal, ok := w.activeGoalNow(!in.hasRun, state.Goal); ok {
		in.goalGiven, in.goalSince, in.goalText = true, goalStartedAt(goal), goalSummaryText(goal)
		in.goal = goal
	}
	if !in.hasRun && !in.goalGiven && w.nextGoalStarted() {
		// The new goal is stated but not written yet (its requirements
		// are being settled): it is the Board's context already.
		in.goalGiven = true
		if mark := w.nextGoalMark(); mark != nil {
			in.goalSince = mark.at
		}
	}
	if in.planning || in.goalGiven {
		in.milestone = w.milestone.Load()
	}
	architectureNext := false
	for _, gate := range v.gates {
		architectureNext = architectureNext || gate.next
	}
	if snap := w.archSnapshotNow(); snap.Loaded {
		in.archAnswering = snap.Status.Answering
		in.archRev, in.archAccepted = w.proposedArchRevision(snap.Status), snap.Status.Accepted
		if !in.hasRun && (in.goalGiven || in.planning) {
			switch {
			case snap.Status.Answering:
				in.milestone = &planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageArch, Now: "the Marshal is answering your request"}}
			case architectureNext:
				in.milestone = &planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageTasks, Now: "planning the tasks"}}
			case in.planning && (in.milestone == nil || in.milestone.Step < stageTasks):
				in.milestone = &planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageTasks, Now: "planning the tasks"}}
			case snap.Status.OwnerAccepted:
				in.milestone = &planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageArch, Now: "applying the architecture you accepted", Applying: true}}
			case snap.Status.Exists && !snap.Status.Accepted && !snap.Status.Withdrawn && in.archReviewFailed != "":
				// A saved review survives a restart; its review server does
				// not. Nothing is "ready to accept" until it is up again.
				in.milestone = &planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageArch, Now: "the architecture review is not open; press a to open it", OwnerTurn: true}}
			case snap.Status.Exists && !snap.Status.Accepted && !snap.Status.Withdrawn:
				in.archReviewReady = true
				in.milestone = &planningMark{PlanningMilestone: app.PlanningMilestone{Step: stageArch, Now: "the architecture is ready for you to accept", OwnerTurn: true}}
			}
		}
	}
	if v.req != nil && !in.hasRun && (in.planning || in.goalGiven) {
		// What this goal needs is still open: an architecture or a plan
		// accepted for an earlier goal moves no stage of this one.
		in.planning = false
		in.milestone = &planningMark{PlanningMilestone: app.PlanningMilestone{Step: 1, Now: "the requirements card is ready for you", OwnerTurn: true}}
	}
	if in.archRev == 0 {
		// The review is not read yet: the pending revision still names
		// the Accept the owner is asked for.
		in.archRev = w.proposedArchRevision(app.ArchitectureStatus{})
	}
	if activity := w.credentialActivity.Load(); activity != nil && activity.runtime == w.beatRuntime.Load() {
		in.credentialActivity = activity.events
	}
	in.notes = w.foldedNotes()
	in.steps, in.lastCall, in.stepsProvider = w.stepsLog().snapshot()
	w.chat.mu.Lock()
	in.chatProvider = w.chat.provider
	w.chat.mu.Unlock()
	in.chatModel, _ = w.v2LiveChat().runs()
	in.stepsModel = marshalModelLabel(firstSet(in.chatProvider, in.stepsProvider), in.chatModel)
	in.marshalProvider = firstSet(in.chatProvider, p.Provider, in.stepsProvider)
	// The NOW line names the Marshal as the top bar does: from the live
	// chat and its probe.
	mi := w.v2MarshalModelIn(in.now)
	if prov := mi.marshalProvider(); prov != "" {
		in.marshalProvider, in.marshalModel = prov, mi.marshalModelLabel(prov)
		in.stepsModel = marshalModelLabel(prov, in.marshalModel)
	}
	in.chatBlocked, in.chatWaiting = w.chatDecisions()
	in.chatAsked = w.boardChatAsked()
	in.ownerGoalSent = w.ownerGoalSent(in)
	in.chatPrompt, in.chatSetup = w.terminalChatPromptKind()
	in.milestone = w.timedMilestone(in)
	w.applyManualFlow(&in)
	in.limits, in.globalCap = marshal.EffectiveWorkerLimits(in.run.Settings)
	in.draftRejected = w.draftRejectedNow()
	in.signInExpired = w.signInExpiredNow()
	if in.fixingPlan() {
		if line, _ := planningContextLine(in.draftRejected.reason); line != "" {
			in.plannerError = firstNonEmpty(in.plannerError, in.draftRejected.reason)
		}
	}
	stallKey, stallReason := stallCondition(in)
	var retry control.MarshalResume
	if strings.HasPrefix(stallKey, "dispatch:") && w.executionClient != nil && in.hold() == nil {
		retry = app.StalledTaskRetry(in.run)
		if retry.StalledTask != "" {
			stallKey = retry.StallRetryKey(in.panel.RunID)
		}
	}
	in.stall = w.stallSince(stallKey, stallReason, in.now)
	if in.stall != nil {
		in.stall.retry = retry
	}
	ui := &w.boardUI
	_, stopped := v.stopNotice()
	if ui.pane(len(v.board.Inbox) > 0 || stopped) == layout.Lanes {
		in.selectedLane = ui.lane
	}
	// A stored result is display data, not state.Marshal: chat startup must
	// remain free to accept a new goal and create a fresh run.
	if !in.hasRun && !in.planning && !in.goalGiven {
		if last := w.lastRun.Load(); last != nil && !w.closedRunRetired(last.panel) {
			in.hasRun, in.lastRun = true, true
			in.panel, in.run = last.panel, last.panel.run
			inbox := in.v.board.Inbox
			in.v.board = last.panel.Board
			in.v.board.Inbox = inbox
		}
	}
	w.settleRunState(&in)
	if manualUnverifiedDelivery(in.run) && w.runtime != nil {
		in.deliveryNotice = app.ManualDeliveryNotice(w.workers.context(), w.store, w.runtime.ProjectID(), in.panel.RunID, in.run)
	}
	return in
}

func (w *Workspace) workFlowPanel(state UIState) *MarshalPanel {
	p := w.currentFlowPanel(state)
	if p != nil && planningFailedForNoGoal(p) && state.Goal.ID != "" && state.Goal.Confirmation != model.ConfirmationCancelled {
		// A new goal supersedes a planning attempt made before it existed.
		return nil
	}
	return p
}

// A closed Manual run can still be the last published panel when the next
// goal is saved. Show the new goal while the closed run remains in history.
func (w *Workspace) currentFlowPanel(state UIState) *MarshalPanel {
	p := state.Marshal
	if w.closedRunRetired(p) {
		// The owner gave a new goal after this run closed.
		return nil
	}
	if closedManualFlowPanel(p) {
		goal := state.Goal
		if goal.ID != "" && goal.Confirmation != model.ConfirmationCancelled && !manualFlowGoalMatches(p, goal) {
			return nil
		}
	} else if p != nil && p.State == marshal.Closed && w.manualModeSeen.Load() {
		if _, active := w.activeGoalNow(true, state.Goal); active {
			return nil
		}
	}
	return p
}

func closedManualFlowPanel(p *MarshalPanel) bool {
	return marshal.ManualSafeguardsOptional && p != nil && (p.State == marshal.Closed || p.run.State == marshal.Closed) &&
		p.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
}

func manualFlowGoalMatches(p *MarshalPanel, goal model.GoalContract) bool {
	return p.goalID != "" && p.goalID == goal.ID && p.goalRevision == goal.Revision
}

// marshalModelLabel is "claude opus-5.5", or whichever half is known.
func marshalModelLabel(provider, model string) string {
	label := ""
	if strings.TrimSpace(provider) != "" {
		label = providerLabel(provider)
	}
	return strings.TrimSpace(label + " " + strings.TrimSpace(model))
}

// firstSet is the first non-blank string, trimmed.
func firstSet(s ...string) string {
	for _, x := range s {
		if x = strings.TrimSpace(x); x != "" {
			return x
		}
	}
	return ""
}

// liveLane reports whether a lane has a worker running its task.
func liveLane(l boardmodel.Lane) bool {
	return (l.State == boardmodel.LaneWorking || l.State == boardmodel.LaneRework) && l.Liveness.Process != app.ProcessExited
}

// timedMilestone times the state actually shown, including new proposals at
// the same planning step. Repeated paints and follower reads keep the timer.
func (w *Workspace) timedMilestone(in flowIn) *planningMark {
	s := w.v2CardState()
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.milestone == nil {
		s.milestoneKey = ""
		return nil
	}
	m := *in.milestone
	key := fmt.Sprintf("%s/%s/%d/%+v", in.goalText, in.goalSince.Format(time.RFC3339Nano), in.archRev, m.PlanningMilestone)
	if key != s.milestoneKey {
		since := in.now
		if s.milestoneKey == "" && !m.Since.IsZero() {
			since = m.Since
		}
		s.milestoneKey, s.milestoneSince = key, since
	}
	m.Since = s.milestoneSince
	return &m
}

// boardChatAsked is shared by the status collector and card/key selection.
func (w *Workspace) boardChatAsked() bool { return w.nativeChatAsked() }

// ownerGoalSent reports whether, with a closed run on the Board, the owner's
// own message (typed in the Marshal chat after the close) is the turn the
// planner runs now: the Board says PLANNING from that moment, before the
// planner records the goal. A message the Marshal answers without a goal
// leaves the closed run as it was once that turn ends.
func (w *Workspace) ownerGoalSent(in flowIn) bool {
	if !in.hasRun || in.run.State != marshal.Closed {
		return false
	}
	var closed time.Time
	for _, e := range in.v.board.Events {
		if e.Type == events.EventTypeMarshalRunClosed || e.Type == events.EventTypeMarshalEscalated && e.TaskID == "" && e.Data["reason"] == app.OwnerClosedReason {
			if e.At.After(closed) {
				closed = e.At
			}
		}
	}
	if closed.IsZero() {
		return false
	}
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if !w.chat.turnRunning || !w.chat.turnOwner {
		return false
	}
	// A /marshal command is not the owner's message to the planner.
	for _, e := range slices.Backward(w.chat.view.Entries()) {
		if e.Role == chat.You {
			return e.At.After(closed) && !typedMarshalCommand(strings.TrimSpace(e.Text))
		}
	}
	return false
}
