package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// A plan the Marshal publishes while its run is still open changes that run:
// it continues on the merged work. A second run beside the first one started
// again from the target branch and left the first one open for ever.

// planChangePoll is how often a consumed draft asks again whether the run
// has finished the work it could not interrupt.
const planChangePoll = time.Second

const (
	planChangeWaitsLine = "The changed plan is saved and waits: the run still has work in progress. It is taken when that work ends."
	planOtherGoalWaits  = "The plan for the new goal is saved and waits: the earlier run still works or waits for your Deliver. Deliver it, or stop it with /stop to close it without delivering."
)

// draftGoalID is the goal a published draft was drafted for, "" when this
// session has none.
func (w *Workspace) draftGoalID(ctx context.Context) string {
	if w.store == nil {
		return ""
	}
	goal, err := w.store.GetActiveGoalContract(ctx, w.sessionID)
	if err != nil {
		return ""
	}
	return goal.ID
}

// draftMustWait reports whether the published draft has to stay where it is
// because the open run has work in progress. Only a draft that can be read
// waits; any other is consumed, so its author learns what is wrong with it.
func (w *Workspace) draftMustWait(ctx context.Context, m *marshalSession, runID, provider, root string) bool {
	m.mu.Lock()
	service := m.service
	m.mu.Unlock()
	if service == nil {
		return false
	}
	run, err := service.Snapshot(ctx, runID)
	if err != nil || run.State == marshal.Closed || run.State == marshal.Drafting {
		return false
	}
	data, err := os.ReadFile(filepath.Join(root, marshalDraftRelativePath))
	if err != nil {
		return false
	}
	draft, err := service.DraftFromProposal(data, provider)
	if err != nil {
		return false
	}
	goalID := w.draftGoalID(ctx)
	target, err := service.PlanDraftTarget(ctx, runID, goalID, draft)
	if err != nil || target != app.DraftWaits {
		return false
	}
	line := planChangeWaitsLine
	if !service.SameGoalRun(ctx, runID, goalID, draft) {
		line = planOtherGoalWaits
	}
	w.noteDraftWaits(m, runID, line)
	return true
}

// noteDraftWaits says once per run and reason that a published draft waits.
func (w *Workspace) noteDraftWaits(m *marshalSession, runID, line string) {
	m.mu.Lock()
	key := runID + "\x00" + line
	said := m.draftWaitSaid == key
	m.draftWaitSaid = key
	m.mu.Unlock()
	if !said {
		w.RecordActivity(line)
		w.holdNotice("draft waits", line+" Do not publish it again.", runID)
	}
}

// persistDraft stores a consumed draft. Work that started on the run between
// the check and the save is waited for: the draft file is already gone, so
// giving up here would lose the owner's change.
func (w *Workspace) persistDraft(ctx context.Context, m *marshalSession, runID string, save func() (marshal.Run, error)) (marshal.Run, error) {
	for {
		run, err := save()
		if !errors.Is(err, app.ErrPlanChangeWaits) {
			return run, err
		}
		w.noteDraftWaits(m, runID, planChangeWaitsLine)
		select {
		case <-ctx.Done():
			return run, err
		case <-time.After(planChangePoll):
		}
	}
}

// afterDraftImported settles what the imported draft leaves behind. On the
// open run, the change the owner applied has arrived, so its hold ends. A
// draft that started another run closes the replaced one, which nothing
// executes any more, and says where its work is.
func (w *Workspace) afterDraftImported(ctx context.Context, m *marshalSession, service *app.MarshalService, previousID, runID string) {
	m.mu.Lock()
	m.draftWaitSaid = ""
	m.mu.Unlock()
	if previousID == runID {
		if c := w.currentChange(); c != nil && c.runID == runID && c.ownerApplied {
			w.releaseChange()
		}
		return
	}
	if service.ActiveExecution(previousID) != "" {
		return
	}
	closed, ended, err := service.CloseSupersededRun(ctx, previousID, runID)
	switch {
	case err != nil:
		w.logTUIError("the replaced run could not be closed", err)
		w.RecordActivity("The earlier run is still open. To close it without delivering, type /marshal close when the new run has ended.")
	case ended:
		w.RecordActivity(supersededRunLine(closed))
		if c := w.currentChange(); c != nil && c.runID == previousID {
			w.releaseChange()
		}
	}
}

func supersededRunLine(closed app.UndeliveredClose) string {
	line := "The earlier run was closed without delivering: the new goal has its own run."
	if closed.Merged {
		line += " Its merged work stays on the branch " + closed.Integration + "."
	}
	return line
}

// olderOpenRun is an Auto run left open behind the session's closed one:
// older versions started a second run for a changed plan. It keeps the work
// mode locked and nothing else shows it.
func (w *Workspace) olderOpenRun(ctx context.Context, service *app.MarshalService, runID string) (string, marshal.Run, bool) {
	id, latest, err := service.Store.LatestMarshalRun(ctx, service.ProjectID)
	run := latest.Value
	if err != nil || id == runID || run.Settings.EffectiveWorkMode() != marshal.WorkModeAuto || service.ActiveExecution(id) != "" {
		return "", marshal.Run{}, false
	}
	open := app.StoppedRunState(run.State) || run.State == marshal.AwaitingUser && run.Pause != nil ||
		run.State == marshal.Drafting && run.AmendmentPendingResume
	return id, run, open
}

// closeOlderRun answers /marshal close when the session's run is closed but
// an earlier one is not. The first close names it, the second one ends it.
func (w *Workspace) closeOlderRun(ctx context.Context, m *marshalSession, service *app.MarshalService, id, runID string) (string, error) {
	if !m.armClose(id, time.Now()) {
		return "An earlier run is still open and its work was not delivered (" + id + ")." + closeAgainLine, nil
	}
	closed, ended, err := service.CloseSupersededRun(ctx, id, runID)
	if err != nil {
		return "", err
	}
	if !ended {
		return "Nothing to close: the last run is already closed.", nil
	}
	reply := "The earlier run is closed without delivering; your branch was not changed."
	if closed.Merged {
		reply += " Its merged work stays on the branch " + closed.Integration + "."
	}
	w.requestRepaint()
	return reply, nil
}
