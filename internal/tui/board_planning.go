package tui

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// planningNow reports whether the Board shows the post-accept planning state:
// no run exists yet, the goal is not cancelled, and the architecture is
// accepted. The acceptance is the review's stored state (the follower reads it
// at start and every 10 s while the Board shows, archSnapshotNow), so a restart
// mid-planning still says the Marshal is planning; the in-memory flag the
// browser Accept sets covers the seconds before that read. A stored acceptance
// counts only with a goal on record. Once a run is on screen the flag ends for
// good.
func (w *Workspace) planningNow(empty bool, goal model.GoalContract) bool {
	if !empty {
		w.planning.Store(false)
		return false
	}
	if w.manualModeSeen.Load() || goal.Confirmation == model.ConfirmationCancelled {
		return false
	}
	snap := w.archSnapshotNow()
	// A revision waiting for the owner's Accept is the owner's turn, not
	// planning: after an accepted revision the stored acceptance said
	// "planning the tasks · nothing" while rev 3 waited (v0.7.5 trial).
	if goal.ID != "" && w.architectureOwnerTurn() {
		return false
	}
	if w.planning.Load() {
		// An Accept with no goal on record plans nothing: the Marshal
		// waits for a goal. Home said "planning the tasks" after the
		// first architecture was accepted before any goal was given.
		if goal.ID == "" {
			return false
		}
		// The flag covers the seconds before the follower reads the
		// review after an Accept; once read, the stored acceptance (the
		// same project contract the Marshal's context reads) decides.
		if snap.Loaded && snap.Status.Exists && !snap.Status.Accepted && !snap.Status.Withdrawn {
			return false
		}
		return true
	}
	if goal.ID == "" || !snap.Loaded || !snap.Status.Accepted {
		return false
	}
	// An accepted architecture whose goal a closed run already delivered
	// is history, not planning.
	if w.goalDelivered(goal) {
		return false
	}
	return true
}

// activeGoalNow returns the active, undelivered goal when no run exists yet.
// Cancelled goals and goals a closed run already delivered are history, so the
// home card returns to asking what to build.
func (w *Workspace) activeGoalNow(empty bool, goal model.GoalContract) (model.GoalContract, bool) {
	if !empty || goal.ID == "" || goal.Confirmation == model.ConfirmationCancelled {
		return model.GoalContract{}, false
	}
	if w.goalDelivered(goal) {
		return model.GoalContract{}, false
	}
	return goal, true
}

// goalDelivered reports whether the latest closed run already delivered goal.
func (w *Workspace) goalDelivered(goal model.GoalContract) bool {
	if last := w.lastRun.Load(); w.manualModeSeen.Load() && last != nil && closedManualFlowPanel(last.panel) {
		return !w.closedRunRetired(last.panel) && manualFlowGoalMatches(last.panel, goal)
	}
	done := w.closedGoal.Load()
	if done == nil || *done == "" {
		return false
	}
	return *done == goal.OriginalRequest || (goal.OriginalRequest == "" && *done == goal.DesiredOutcome)
}

// goalSummaryText is the active goal's plain-English one-line summary for the
// home card: the desired outcome when set, else the original request, redacted
// and stripped of control characters. It never falls back to the goal ID.
func goalSummaryText(g model.GoalContract) string {
	raw := firstNonEmpty(firstLine(g.DesiredOutcome), firstLine(g.OriginalRequest))
	if raw == "" {
		return ""
	}
	return strings.TrimSpace(cleanBoard(RedactContent(raw, nil)))
}

// goalStartedAt is when the active goal was given (CreatedAt, falling back to
// UpdatedAt when CreatedAt is zero).
func goalStartedAt(g model.GoalContract) time.Time {
	if !g.CreatedAt.IsZero() {
		return g.CreatedAt
	}
	return g.UpdatedAt
}

// goalStore returns the store to read goal and closed-run state from, preferring
// w.store and falling back to the attached runtime's store.
func (w *Workspace) goalStore() *queryReader {
	w.mu.RLock()
	st, rt := w.store, w.runtime
	w.mu.RUnlock()
	if st == nil && rt != nil {
		st = rt.Store()
	}
	if st == nil {
		return nil
	}
	r := queryReader{app.NewStoreControlAdapter(rt, st)}
	return &r
}

// refreshActiveGoal reads the session's active goal (goal_active) and latest
// closed run's delivered goal off the paint path, repaints when either changes,
// so a goal written outside the TUI command loop (e.g. MCP or CLI while the
// Marshal plans) updates the home card and header promptly.
func (w *Workspace) refreshActiveGoal(ctx context.Context) {
	st := w.goalStore()
	w.mu.RLock()
	session := w.sessionID
	prev := w.state.Goal
	w.mu.RUnlock()
	if st == nil {
		return
	}
	goal, err := st.GetActiveGoalContract(ctx, session)
	if ctx.Err() != nil {
		return
	}
	changed := w.readClosedGoal(ctx)
	if err == nil {
		if goalChanged(prev, goal) {
			w.mu.Lock()
			w.state.Goal = goal
			w.mu.Unlock()
			changed = true
			if goalReplaced(prev, goal) {
				w.noteNextGoal(time.Now())
			}
		}
		if w.retireNextForGoal(goal) {
			changed = true
		}
	}
	if w.refreshMilestone(time.Now()) {
		changed = true
	}
	if changed && w.boardVisible() {
		w.requestRepaint()
	}
}

func goalChanged(a, b model.GoalContract) bool {
	return a.ID != b.ID ||
		a.Revision != b.Revision ||
		a.Confirmation != b.Confirmation ||
		a.DesiredOutcome != b.DesiredOutcome ||
		a.OriginalRequest != b.OriginalRequest ||
		!a.CreatedAt.Equal(b.CreatedAt) ||
		!a.UpdatedAt.Equal(b.UpdatedAt)
}

// retireNextForGoal closes the finished run's "what next?" card once the
// owner gave a new goal after it: the card asked for that goal, and it must
// not stay first on the Board while the new goal waits for decisions.
func (w *Workspace) retireNextForGoal(goal model.GoalContract) bool {
	next := w.currentNext()
	if next == nil {
		return false
	}
	if _, active := w.activeGoalNow(true, goal); !active || !goal.CreatedAt.After(next.At) {
		return false
	}
	w.clearNext()
	return true
}

type finishedRun struct {
	panel    *MarshalPanel
	revision int64
	// thisSession: the run was not stored when this process first read the
	// history, so it started in this session.
	thisSession bool
}

// withManualFlowGoal reads the plan binding before a closed panel is published
// or retained, so both Board views can match it without reading the store.
func (w *Workspace) withManualFlowGoal(ctx context.Context, p *MarshalPanel) *MarshalPanel {
	if !closedManualFlowPanel(p) || p.run.PlanID == "" || p.run.PlanVersion < 1 || p.goalID != "" {
		return p
	}
	w.mu.RLock()
	st, rt := w.store, w.runtime
	w.mu.RUnlock()
	if st == nil && rt != nil {
		st = rt.Store()
	}
	if st == nil {
		return p
	}
	id, revision, err := st.PlanGoalRevision(ctx, p.run.PlanID, p.run.PlanVersion)
	if err != nil {
		return p
	}
	panel := *p
	panel.goalID, panel.goalRevision = id, revision
	return &panel
}

// readClosedGoal caches the latest finished result and its delivered goal,
// and reports whether either changed. LatestMarshalRun prefers an active run,
// so history is cleared as soon as a new stored run exists. It reads the
// store, so it runs on the architecture follower, never on the paint path.
func (w *Workspace) readClosedGoal(ctx context.Context) bool {
	st := w.goalStore()
	if st == nil {
		return false
	}
	project := w.projectID
	if w.runtime != nil {
		if w.projectIdentity == "" || string(w.projectIdentity) != w.runtime.ProjectIdentity() {
			return false
		}
		if service := w.runtime.Marshal(); service != nil {
			reader := queryReader{app.NewStoreControlAdapter(w.runtime, service.Store)}
			st, project = &reader, service.ProjectID
		}
	}
	historyChanged := w.readManualRunHistory(ctx, project)
	id, record, err := st.LatestMarshalRun(ctx, project)
	prev := w.closedGoal.Load()
	last := w.lastRun.Load()
	if err != nil || record.Value.State != marshal.Closed {
		w.closedGoal.Store(nil)
		w.lastRun.Store(nil)
		return historyChanged || prev != nil || last != nil
	}
	changed := last == nil || last.panel.RunID != id || last.revision != record.Revision
	if changed {
		evs, err := st.MarshalDecisions(ctx, id)
		if err != nil {
			return false
		}
		panel := newMarshalPanel(id, "", record.Value, "last finished run")
		panel.Board = boardmodel.Project(boardmodel.Snapshot{RunID: id, Run: record.Value}, evs)
		w.mu.RLock()
		reviewStore := w.store
		w.mu.RUnlock()
		panel.manualReviews = readManualReviewOutcomes(ctx, reviewStore, panel)
		// Keep only durable final state: there are no live workers or owner requests.
		w.lastRun.Store(&finishedRun{panel: w.withManualFlowGoal(ctx, panel), revision: record.Revision})
	}
	goal := record.Value.GoalBinding
	w.closedGoal.Store(&goal)
	return historyChanged || changed || prev == nil || *prev != goal
}

// readManualRunHistory refreshes the retained runs off the paint path.
func (w *Workspace) readManualRunHistory(ctx context.Context, project string) bool {
	w.mu.RLock()
	st, rt := w.store, w.runtime
	w.mu.RUnlock()
	if st == nil && rt != nil {
		st = rt.Store()
	}
	if st == nil {
		return false
	}
	records, err := st.MarshalRuns(ctx, project)
	if err != nil {
		return false
	}
	previous := w.manualRunHistory.Load()
	cached := make(map[string]finishedRun)
	if previous != nil {
		for _, saved := range *previous {
			cached[saved.panel.RunID] = saved
		}
	}
	base := w.sessionRunBase.Load()
	if base == nil {
		first := make(map[string]int64, len(records))
		for id, record := range records {
			first[id] = record.Revision
		}
		w.sessionRunBase.CompareAndSwap(nil, &first)
		base = &first
	}
	var runs []finishedRun
	for id, record := range records {
		if record.Value.Settings.EffectiveWorkMode() != marshal.WorkModeManual || len(record.Value.Tasks) == 0 {
			continue
		}
		if saved, ok := cached[id]; ok && saved.revision == record.Revision {
			runs = append(runs, saved)
			continue
		}
		// The snapshot has task states. Its decisions distinguish owner
		// drops from cancellations and name the independent reviewer.
		decisions, err := st.MarshalDecisions(ctx, id)
		if err != nil {
			return false
		}
		panel := newMarshalPanel(id, "", record.Value, "")
		panel.Board = boardmodel.Project(boardmodel.Snapshot{RunID: id, Run: record.Value}, decisions)
		panel.cutOffs, panel.failedBuilds = w.readBuildEnds(ctx, panel)
		_, known := (*base)[id]
		runs = append(runs, finishedRun{panel: panel, revision: record.Revision, thisSession: !known})
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].panel.RunID > runs[j].panel.RunID })
	if previous != nil && slices.EqualFunc(*previous, runs, func(a, b finishedRun) bool {
		return a.panel.RunID == b.panel.RunID && a.revision == b.revision
	}) || previous == nil && len(runs) == 0 {
		return false
	}
	w.manualRunHistory.Store(&runs)
	return true
}

// planningMark is the planning milestone the home card shows and since when
// the Marshal has been at it.
type planningMark struct {
	app.PlanningMilestone
	// Since is when this follower first saw the milestone. It is not stored,
	// so after a restart it counts from the first read; the headline's
	// elapsed time still counts from the goal.
	Since time.Time
}

// refreshMilestone reads where the Marshal's planning stands from the same
// records as the goal handoff, off the paint path, and reports whether the
// home card's milestone changed. A milestone that holds keeps its first-seen
// time so the card can say how long the Marshal has been at this step.
func (w *Workspace) refreshMilestone(now time.Time) bool {
	w.mu.RLock()
	p := w.state.Marshal
	w.mu.RUnlock()
	running := p != nil && !w.closedRunRetired(p)
	var next *planningMark
	if !running {
		if h, ok := w.marshalGoalHandoff(""); ok {
			if m, ok := app.MarshalPlanningMilestone(h); ok {
				next = &planningMark{PlanningMilestone: m, Since: now}
			}
		}
	}
	prev := w.milestone.Load()
	switch {
	case next == nil && prev == nil:
		return false
	case next != nil && prev != nil && next.PlanningMilestone == prev.PlanningMilestone:
		return false
	}
	w.milestone.Store(next)
	return true
}
