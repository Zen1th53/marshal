package tui

import (
	"context"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// rebuildAfterChatReturn is what a send-back with a note ordered in the chat
// does once the task is back: in a Manual run it builds the task again at once
// (the same build /marshal build runs, whose brief carries the note) instead of
// leaving it parked for a separate "build". The Board's own /marshal return keeps
// parking the task. When the task is not sent back yet (the command is queued),
// the run is paused or the build cannot start, the task stays as it is and the
// reply says so plainly.
func (w *Workspace) rebuildAfterChatReturn(ctx context.Context, service *app.MarshalService, runID, task, reply string) string {
	if !app.IsMarshalChatOrder(ctx) {
		return reply
	}
	run, err := service.Snapshot(ctx, runID)
	if err != nil || run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return reply
	}
	i := slices.IndexFunc(run.Tasks, func(t marshal.Task) bool { return t.PlanTaskID == task })
	if i < 0 || run.Tasks[i].State != marshal.Returned {
		return reply
	}
	label := runID + "/" + task
	parked := "Task " + task + " was sent back; type build " + task + " or tell me to rebuild."
	if run.Pause != nil {
		return strings.TrimSpace(reply + " " + parked)
	}
	started, err := w.startManualBuild(app.WithMarshalChatOrder(ctx), runID, task, func(bg context.Context) (string, error) {
		return w.manualRunCommand(app.WithMarshalChatOrder(bg), "build", []string{label})
	}, chatCallWait(ctx, manualBuildStartWait))
	if err != nil {
		return strings.TrimSpace(reply + " " + parked + " It could not start building again: " + manualPlainError(err).Error())
	}
	reply = strings.Replace(reply, " Use /marshal build "+label+" when ready.", "", 1)
	return strings.TrimSpace(reply + " It is being built again with your note. " + manualChatBuildReply(task, started))
}
