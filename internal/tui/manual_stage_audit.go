package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/google/uuid"
)

// manualStageEvent is the audit event of a Manual planning stage: one when
// it starts and one when it ends, with its time and outcome, so a stage that
// runs long or dies is visible in the audit log, not only on the Board.
const manualStageEvent = "MARSHAL_MANUAL_STAGE"

// architectureDraftEvent records a structure draft MARSHAL made from the code.
const architectureDraftEvent = "MARSHAL_ARCHITECTURE_DRAFT"

// auditManualStage appends a stage's start ("started") or end ("ended",
// "failed", "stopped") to the audit log. It never blocks the stage: a failed
// write goes to the error log only.
func (w *Workspace) auditManualStage(id, stage, source, state string, elapsed time.Duration, cause error) {
	if w.store == nil || w.projectID == "" {
		return
	}
	data := map[string]any{"stage_id": id, "stage": strings.TrimPrefix(stage, manualChatStagePrefix), "state": state, "source": source}
	if state != "started" {
		data["elapsed_ms"] = elapsed.Milliseconds()
	}
	if cause != nil {
		data["reason"] = firstLine(RedactContent(cause.Error(), nil))
	}
	w.appendAudit(manualStageEvent, id+"-"+state, data)
}

// auditArchitectureDraft records a structure draft stored as a revision.
func (w *Workspace) auditArchitectureDraft(revision int64, parts int, elapsed time.Duration) {
	if w.store == nil || w.projectID == "" {
		return
	}
	w.appendAudit(architectureDraftEvent, fmt.Sprintf("arch-draft-%d-%s", revision, uuid.NewString()),
		map[string]any{"revision": revision, "parts": parts, "elapsed_ms": elapsed.Milliseconds(), "model": "none"})
}

// structureDraftClock is a short elapsed time: "0.4s", "12s", "2m05s".
func structureDraftClock(d time.Duration) string {
	switch {
	case d < 10*time.Second:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

func (w *Workspace) appendAudit(kind, id string, data map[string]any) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.workers.context()), 5*time.Second)
	defer cancel()
	event := model.Event{ID: kind + "-" + id, Type: kind, ProjectID: w.projectID, Timestamp: time.Now().UTC(), Data: data}
	if err := w.store.AppendEvent(ctx, nil, event); err != nil {
		w.logTUIError("record "+kind, err)
	}
}
