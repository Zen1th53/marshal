package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/execution"
)

// ensureMarshalDraftWatch starts the draft watcher for a Marshal chat launch
// unless one is already running. Every launch path (automatic start, model
// switch, crash restart, /marshal chat) must import the Marshal's drafts; a
// chat whose drafts nobody imports stalls the whole flow. Without a runtime
// no draft can be imported, so nothing is started.
func (w *Workspace) ensureMarshalDraftWatch(root, provider, runID string) {
	if w.runtime == nil || !w.nativeChatActive() && !w.isTmuxActive() {
		return
	}
	m := w.marshalSession()
	m.mu.Lock()
	running := false
	if m.draftDone != nil {
		select {
		case <-m.draftDone:
		default:
			running = true
		}
	}
	if m.runID != "" {
		runID = m.runID
	}
	m.mu.Unlock()
	if running {
		return
	}
	if runID == "" {
		runID = loadChatBinding(root).RunID
	}
	if runID == "" {
		runID = fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
	}
	w.watchMarshalDraft(m, runID, root, provider, "")
}

// marshalDraftRejected retains consumed producer bytes and reports a finite
// stage with a runtime-written reason. Draft contents stay private: a
// validation refusal is described only by app.DraftRejectionReason (a field
// path and a fixed rule). The Marshal is woken with the reason and the Board
// shows the refusal until a draft is imported.
func (w *Workspace) marshalDraftRejected(m *marshalSession, runID, provider, stage string, cause ...error) {
	switch stage {
	case "draft validation failed", "plan pack transfer failed", "plan pack validation failed", "canonical Process 04 evidence unavailable", "draft import unavailable":
	default:
		return
	}
	m.mu.Lock()
	current := m.runID == runID
	m.mu.Unlock()
	if !current {
		return
	}
	note := "Marshal " + stage + "; consumed draft retained. Review it and any transferred plan pack before preparing a fresh handoff."

	// The exact runtime reason is what lets the Marshal correct and
	// republish the draft. Draft validation errors can quote untrusted draft
	// content, so that stage repeats only the safe reason the runtime built
	// (a field path and a fixed rule); the other stages are runtime-side.
	// Only the validation reason, built from field positions and fixed
	// rules, goes into the chat notice; a runtime-side reason can name pack
	// files or task ids, so the notice points at the inbox note for it.
	reason, told := "", ""
	for _, err := range cause {
		if err == nil {
			continue
		}
		if stage == "draft validation failed" {
			reason = app.DraftRejectionReason(err)
			told = reason
		} else {
			reason = RedactContent(err.Error(), nil)
		}
		break
	}
	if reason != "" {
		note += " Reason: " + reason
	}
	note += " The draft watcher remains active: publish a corrected draft to import it."
	markReason := told
	if line, _ := planningContextLine(reason); line != "" {
		markReason = reason
	}
	w.markDraftRejected(runID, stage, markReason, time.Now())
	activity, status := note, note
	if stage == "canonical Process 04 evidence unavailable" {
		activity = draftRefusalActivity(reason)
		status = "Plan refused. See Activity for the reason."
		if draftContextReread(reason) {
			// An expected re-read (after the owner's Accept, say) is no
			// refusal: the Board says what happens, not an alarm.
			status = activity
		}
	}
	w.marshalPublish(m, runID, w.marshalPanelWithNote(runID, provider, status))
	w.RecordActivity(activity)
	if view, err := openMarshalInbox(w.workDir); err == nil {
		if view.write(fmt.Sprintf("## runtime · %s · draft rejected\n\n%s\nRun: %s\n", time.Now().UTC().Format(time.RFC3339), note, runID)) == nil {
			_ = view.trim()
		}
	}
	w.tellMarshalDraftRejected(draftRejectNotice(told))
}

// draftSupersedesRun reports whether a published draft must become a fresh
// run instead of the watched one. The import caller can keep a run that
// is paused for an amendment.
func draftSupersedesRun(snapshotErr error) bool {
	return snapshotErr == nil
}

// marshalDraftReady reports a validated, published draft waiting for import.
func marshalDraftReady(root string) bool {
	path := filepath.Join(root, marshalDraftRelativePath)
	if _, err := os.Stat(path + ".ready"); err != nil {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// cancelSupersededTaskLanes cancels unfinished task lanes left by an earlier
// plan once a new plan replaced it. Their file-scope leases would otherwise
// refuse the new plan's lanes ("task lane scope conflicts").
func (w *Workspace) cancelSupersededTaskLanes(ctx context.Context, planID string) {
	if w.runtime == nil || w.runtime.Execution() == nil || w.runtime.Execution().Engine() == nil || planID == "" {
		return
	}
	runs, err := w.runtime.Execution().ListRuns(ctx)
	if err != nil {
		return
	}
	parents := make(map[string]string, len(runs))
	for _, run := range runs {
		parents[run.RunID] = run.PlanID
	}
	for _, lane := range runs {
		if lane.ParentRunID == "" || lane.State.IsTerminal() || lane.State == execution.RunDonePendingVerification {
			continue
		}
		if plan := parents[lane.ParentRunID]; plan == "" || plan == planID {
			continue
		}
		if _, err := w.runtime.Execution().Engine().ControlRun(ctx, lane.RunID, "cancel", lane.Version); err == nil {
			w.RecordActivity("Cancelled task lane " + lane.RunID + " of a superseded plan")
		}
	}
}
