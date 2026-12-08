//go:build !governed

package tui

import "context"

// manualBuiltAlready says, for a chat "build <task>" on a task whose hand-in
// exists and was not reviewed, that it is already built (and what can be done
// next) instead of building it again.
func (w *Workspace) manualBuiltAlready(ctx context.Context, taskID string) (string, bool) {
	_, service, current, _, err := w.marshalActive(ctx)
	if err != nil || service == nil {
		return "", false
	}
	runID, task := w.manualTaskTarget(ctx, current, taskID)
	if runID == "" {
		return "", false
	}
	reply, built := service.ManualBuiltUnreviewed(ctx, runID, task)
	if built && runID != current {
		reply = "Run " + runID + ": " + reply
	}
	return reply, built
}
